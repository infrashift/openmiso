// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	envoy_config_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_discovery_v3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/hashicorp/go-metrics"
	goversion "github.com/hashicorp/go-version"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/infrashift/openmiso/agent/envoyextensions"
	external "github.com/infrashift/openmiso/agent/grpc-external"
	"github.com/infrashift/openmiso/agent/grpc-external/limiter"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/xds/extensionruntime"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/envoyextensions/extensioncommon"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/version"
)

// errOverwhelmed returns the error for a stream that the server cannot take.
func errOverwhelmed() error {
	return status.Error(codes.ResourceExhausted, "this server has too many xDS streams open, please try another")
}

type deltaRecvResponse int

const (
	deltaRecvResponseNack deltaRecvResponse = iota
	deltaRecvResponseAck
	deltaRecvNewSubscription
	deltaRecvUnknownType
)

// ADSDeltaStream is a short name for the delta stream type of the ADS server.
type ADSDeltaStream = envoy_discovery_v3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer

// DeltaAggregatedResources implements envoy_discovery_v3.AggregatedDiscoveryServiceServer
func (s *Server) DeltaAggregatedResources(stream ADSDeltaStream) error {
	defer s.activeStreams.Increment(stream.Context())()

	// The channel gets the requests from the stream.
	reqCh := make(chan *envoy_discovery_v3.DeltaDiscoveryRequest)
	// done tells the receive goroutine that processDelta does not read reqCh
	// any more.
	done := make(chan struct{})
	go s.recvDeltaRequests(stream, reqCh, done)

	err := s.processDelta(stream, reqCh)
	close(done)
	if err != nil {
		s.Logger.Error("Error handling ADS delta stream", "xdsVersion", "v3", "error", err)
	}

	return err
}

// recvDeltaRequests sends each request of the stream to reqCh. It closes
// reqCh when Recv fails, which tells processDelta that the client stopped.
// It returns when done closes, also when it waits to send a request. Before,
// the goroutine stayed blocked on the send after processDelta returned.
func (s *Server) recvDeltaRequests(
	stream ADSDeltaStream,
	reqCh chan<- *envoy_discovery_v3.DeltaDiscoveryRequest,
	done <-chan struct{},
) {
	// semscope: allow(NASA-P10-02) the loop runs for the life of the stream, and Recv fails when the stream ends
	for {
		req, err := stream.Recv()
		if err != nil {
			select {
			case <-done:
				// processDelta stopped first. The error is the end of the stream.
			default:
				s.Logger.Error("Error receiving new DeltaDiscoveryRequest; closing request channel", "error", err)
				close(reqCh)
			}
			return
		}
		select {
		case reqCh <- req:
		case <-done:
			return
		}
	}
}

const (
	stateDeltaInit int = iota
	stateDeltaPendingInitialConfig
	stateDeltaRunning
)

func (s *Server) processDelta(stream ADSDeltaStream, reqCh <-chan *envoy_discovery_v3.DeltaDiscoveryRequest) error {
	// Handle invalid ACL tokens up-front.
	if _, err := s.authenticate(stream.Context()); err != nil {
		return err
	}

	ds := s.newDeltaStream(stream)
	// The watch starts in the state machine. Stop it when the stream ends.
	defer ds.cancelWatch()

	// semscope: allow(NASA-P10-02) the stream event loop runs until the proxy closes the stream
	for {
		event, err := ds.waitForEvent(reqCh)
		if err != nil {
			return err
		}
		switch event {
		case deltaEventStop:
			return nil
		case deltaEventSkip:
			continue
		case deltaEventRun:
			// Run the state machine.
		}
		if err := ds.step(); err != nil {
			return err
		}
	}
}

// deltaEvent tells processDelta what to do after an event of the stream.
type deltaEvent int

const (
	// deltaEventRun runs the state machine.
	deltaEventRun deltaEvent = iota
	// deltaEventSkip waits for the next event.
	deltaEventSkip
	// deltaEventStop ends the stream.
	deltaEventStop
)

// deltaStream is the state of one incremental xDS stream.
type deltaStream struct {
	server    *Server
	stream    ADSDeltaStream
	generator *ResourceGenerator
	handlers  map[string]*xDSDeltaType

	cfgSnap *proxycfg.ConfigSnapshot
	node    *envoy_config_core_v3.Node
	stateCh <-chan *proxycfg.ConfigSnapshot
	drainCh limiter.SessionTerminatedChan
	// semscope: allow(NASA-P10-09) the proxycfg watch returns its cancel function
	watchCancel func()
	nonce       uint64 // xDS requires a unique nonce to correlate response/request pairs
	ready       bool   // set to true after the first snapshot arrives

	// need to run a small state machine to get through initial authentication.
	state     int
	authTimer <-chan time.Time

	streamStartTime time.Time
	streamStarted   bool

	// resourceMap is the state of the world (SoTW) that the stream sends to Envoy
	// in increments.
	//
	// type => name => proto
	resourceMap *xdscommon.IndexedResources

	// currentVersions are the xDS versions of the resources.
	//
	// type => name => version (the current versions of the server)
	currentVersions map[string]map[string]string
}

// newDeltaStream returns the state of a new stream.
func (s *Server) newDeltaStream(stream ADSDeltaStream) *deltaStream {
	generator := NewResourceGenerator(
		stream.Context(),
		logging.Named(s.Logger, logging.XDS).With("xdsVersion", "v3"),
		s.CfgFetcher,
		true,
	)
	return &deltaStream{
		server:          s,
		stream:          stream,
		generator:       generator,
		handlers:        newDeltaHandlers(generator, stream),
		state:           stateDeltaInit,
		streamStartTime: time.Now(),
		resourceMap:     xdscommon.EmptyIndexedResources(),
		currentVersions: make(map[string]map[string]string),
	}
}

// newDeltaHandlers returns the handlers for each type of request we currently
// care about.
func newDeltaHandlers(generator *ResourceGenerator, stream ADSDeltaStream) map[string]*xDSDeltaType {
	handlers := map[string]*xDSDeltaType{
		// Ingress and API gateways can send an empty LDS list.
		xdscommon.ListenerType: newDeltaType(generator, stream, xdscommon.ListenerType,
			[]structs.ServiceKind{structs.ServiceKindIngressGateway, structs.ServiceKindAPIGateway}),
		// Ingress and API gateways can send an empty RDS list.
		xdscommon.RouteType: newDeltaType(generator, stream, xdscommon.RouteType,
			[]structs.ServiceKind{structs.ServiceKindIngressGateway, structs.ServiceKindAPIGateway}),
		// Mesh, ingress, API and terminating gateways can send an empty CDS list.
		xdscommon.ClusterType: newDeltaType(generator, stream, xdscommon.ClusterType,
			[]structs.ServiceKind{
				structs.ServiceKindMeshGateway, structs.ServiceKindTerminatingGateway,
				structs.ServiceKindIngressGateway, structs.ServiceKindAPIGateway,
			}),
		xdscommon.EndpointType: newDeltaType(generator, stream, xdscommon.EndpointType, nil),
		xdscommon.SecretType:   newDeltaType(generator, stream, xdscommon.SecretType, nil), // TODO allowEmptyFn
	}

	// A cluster contains its endpoints, and a listener contains its routes. When
	// the outer resource changes, Envoy clears the list of inner resources.
	//
	// Then the server must change its copy of the Envoy state, so that it
	// sends the inner resources again.
	//
	// Refer to: https://github.com/envoyproxy/envoy/issues/13009
	handlers[xdscommon.ListenerType].deltaChild = &xDSDeltaChild{
		childType:     handlers[xdscommon.RouteType],
		childrenNames: make(map[string][]string),
	}
	handlers[xdscommon.ClusterType].deltaChild = &xDSDeltaChild{
		childType:     handlers[xdscommon.EndpointType],
		childrenNames: make(map[string][]string),
	}
	return handlers
}

// cancelWatch stops the proxycfg watch, if it started.
func (ds *deltaStream) cancelWatch() {
	if ds.watchCancel != nil {
		ds.watchCancel()
	}
}

func (ds *deltaStream) extendAuthTimer() {
	ds.authTimer = time.After(ds.server.AuthCheckFrequency)
}

func (ds *deltaStream) checkStreamACLs() error {
	return ds.server.authorize(ds.stream.Context(), ds.cfgSnap)
}

// waitForEvent waits for the next event of the stream and handles it.
func (ds *deltaStream) waitForEvent(reqCh <-chan *envoy_discovery_v3.DeltaDiscoveryRequest) (deltaEvent, error) {
	select {
	case <-ds.drainCh:
		ds.generator.Logger.Debug("draining stream to rebalance load")
		metrics.IncrCounter(metricKey(metricStreamDrained), 1)
		return deltaEventStop, errOverwhelmed()
	case <-ds.authTimer:
		// It's been too long since a Discovery{Request,Response} so recheck ACLs.
		if err := ds.checkStreamACLs(); err != nil {
			return deltaEventStop, err
		}
		ds.extendAuthTimer()
		return deltaEventRun, nil

	case req, ok := <-reqCh:
		if !ok {
			// reqCh closes when stream.Recv fails. This shows that the client stopped.
			// The stream context stops only when the RPC method returns, and that
			// occurs only after this function returns. So do not wait for the context.
			return deltaEventStop, nil
		}
		return ds.handleRequest(req)

	case cs, ok := <-ds.stateCh:
		if !ok {
			// stateCh closes when the server cancels the watch (with the defer at exit),
			// or when the proxycfg.Manager gets an error that it cannot recover from.
			// An example is a deleted ACL token.
			//
			// This is the second case. In the first case, the loop ended before.
			return deltaEventStop, status.Error(codes.Aborted, "xDS stream terminated due to an irrecoverable error, please try again")
		}
		return deltaEventRun, ds.handleSnapshot(cs)
	}
}

// handleRequest handles a discovery request from Envoy.
func (ds *deltaStream) handleRequest(req *envoy_discovery_v3.DeltaDiscoveryRequest) (deltaEvent, error) {
	ds.generator.logTraceRequest("Incremental xDS v3", req)

	if req.TypeUrl == "" {
		return deltaEventStop, status.Errorf(codes.InvalidArgument, "type URL is required for ADS")
	}

	if ds.node == nil && req.Node != nil {
		ds.node = req.Node
		features, err := xdscommon.DetermineSupportedProxyFeatures(req.Node)
		if err != nil {
			return deltaEventStop, status.Error(codes.InvalidArgument, err.Error())
		}
		ds.generator.ProxyFeatures = features
	}

	handler, ok := ds.handlers[req.TypeUrl]
	if !ok {
		return deltaEventRun, nil
	}
	switch handler.Recv(req) {
	case deltaRecvNewSubscription:
		ds.generator.trace("subscribing to type", "typeUrl", req.TypeUrl)

	case deltaRecvResponseNack:
		ds.generator.trace("got nack response for type", "typeUrl", req.TypeUrl)

		// New xDS resources from the same snapshot do not cause an ACK from Envoy.
		// So wait for a new request or snapshot.
		return deltaEventSkip, nil

	case deltaRecvResponseAck, deltaRecvUnknownType:
		// Run the state machine.
	}
	return deltaEventRun, nil
}

// handleSnapshot makes, indexes and hashes the xDS resources of a new
// snapshot.
func (ds *deltaStream) handleSnapshot(cs *proxycfg.ConfigSnapshot) error {
	ds.cfgSnap = cs

	newRes, err := ds.generator.AllResourcesFromSnapshot(cs)
	if err != nil {
		return status.Errorf(codes.Unavailable, "failed to generate all xDS resources from the snapshot: %v", err)
	}

	// index and hash the xDS structures
	newResourceMap := xdscommon.IndexResources(ds.generator.Logger, newRes)

	if ds.server.ResourceMapMutateFn != nil {
		ds.server.ResourceMapMutateFn(newResourceMap)
	}

	if newResourceMap, err = ds.server.applyEnvoyExtensions(newResourceMap, cs, ds.node); err != nil {
		// err is already a status error.
		return err
	}

	if err = populateChildIndexMap(newResourceMap); err != nil {
		return status.Errorf(codes.Unavailable, "failed to index xDS resource versions: %v", err)
	}

	newVersions, err := computeResourceVersions(newResourceMap)
	if err != nil {
		return status.Errorf(codes.Unavailable, "failed to compute xDS resource versions: %v", err)
	}

	ds.resourceMap = newResourceMap
	ds.currentVersions = newVersions
	ds.ready = true
	return nil
}

// step runs the state machine one time.
func (ds *deltaStream) step() error {
	switch ds.state {
	case stateDeltaInit:
		return ds.startWatch()
	case stateDeltaPendingInitialConfig:
		if ds.cfgSnap == nil {
			// Nothing we can do until we get the initial config
			return nil
		}

		// Got config, try to authenticate next.
		ds.state = stateDeltaRunning
		ds.upgradeLogger()
		ds.generator.trace("Got initial config snapshot")

		// Process the new config now. If not, the stream does not send a response.
		return ds.sendIfReady()
	case stateDeltaRunning:
		return ds.sendIfReady()
	}
	return nil
}

// startWatch starts the proxycfg watch of the proxy of the stream.
func (ds *deltaStream) startWatch() error {
	if ds.node == nil {
		// This cannot occur: stateCh is nil until the first request. But do not
		// panic.
		return nil
	}

	nodeName := ds.node.GetMetadata().GetFields()["node_name"].GetStringValue()
	if nodeName == "" {
		nodeName = ds.server.NodeName
	}

	// Start authentication process, we need the proxyID
	proxyID := structs.NewServiceID(ds.node.Id, parseEnterpriseMeta(ds.node))

	// Watch the config of the proxy.
	options, err := external.QueryOptionsFromContext(ds.stream.Context())
	if err != nil {
		return status.Errorf(codes.Internal, "failed to watch proxy service: %s", err)
	}

	stateCh, drainCh, watchCancel, err := ds.server.CfgSrc.Watch(proxyID, nodeName, options.Token)
	switch {
	case errors.Is(err, limiter.ErrCapacityReached):
		return errOverwhelmed()
	case err != nil:
		return status.Errorf(codes.Internal, "failed to watch proxy service: %s", err)
	}
	ds.stateCh, ds.drainCh, ds.watchCancel = stateCh, drainCh, watchCancel

	ds.generator.Logger = ds.generator.Logger.With("service_id", proxyID.String()) // Add the service ID to the logs.

	ds.generator.trace("watching proxy, pending initial proxycfg snapshot for xDS")

	// Now wait for the config so we can check ACL
	ds.state = stateDeltaPendingInitialConfig
	return nil
}

// upgradeLogger names the logger after the kind of the proxy.
func (ds *deltaStream) upgradeLogger() {
	switch ds.cfgSnap.Kind {
	case structs.ServiceKindTerminatingGateway:
		ds.generator.Logger = logging.Named(ds.generator.Logger, logging.TerminatingGateway)
	case structs.ServiceKindMeshGateway:
		ds.generator.Logger = logging.Named(ds.generator.Logger, logging.MeshGateway)
	case structs.ServiceKindIngressGateway:
		ds.generator.Logger = logging.Named(ds.generator.Logger, logging.IngressGateway)
	default:
		// The other kinds keep the logger.
	}
}

// sendIfReady checks the ACLs and sends the changed resources, when the
// stream has a snapshot.
func (ds *deltaStream) sendIfReady() error {
	// Check ACLs on every Discovery{Request,Response}.
	if err := ds.checkStreamACLs(); err != nil {
		return err
	}
	// For the first time through the state machine, this is when the
	// timer is first started.
	ds.extendAuthTimer()

	if !ds.ready {
		ds.generator.trace("Skipping delta computation because we haven't gotten a snapshot yet")
		return nil
	}

	ds.generator.trace("Invoking all xDS resource handlers and sending changed data if there are any")

	if !ds.streamStarted {
		ds.streamStarted = true
		metrics.MeasureSince(metricKey(metricStreamStart), ds.streamStartTime)
	}

	for _, op := range xDSUpdateOrder() {
		if ds.dependentUpdatesPending(op.TypeURL) {
			// An ACK from Envoy starts the select statement of processDelta again. Then
			// the stream tries to send the skipped updates again. The later operations
			// also wait for the ACK.
			return nil
		}
		err := ds.handlers[op.TypeURL].SendIfNew(
			ds.cfgSnap.Kind,
			ds.currentVersions[op.TypeURL],
			ds.resourceMap,
			&ds.nonce,
			op.Upsert,
			op.Remove,
		)
		if err != nil {
			return status.Errorf(codes.Unavailable,
				"failed to send %sreply for type %q: %v",
				op.errorLogNameReplyPrefix(),
				op.TypeURL, err)
		}
	}
	return nil
}

// dependentUpdatesPending tells if the listeners or the routes must wait,
// because the clusters or the endpoints have un-ACKed updates.
func (ds *deltaStream) dependentUpdatesPending(typeURL string) bool {
	if typeURL != xdscommon.ListenerType && typeURL != xdscommon.RouteType {
		return false
	}
	for _, dependent := range []string{xdscommon.ClusterType, xdscommon.EndpointType} {
		if h := ds.handlers[dependent]; h.registered && len(h.pendingUpdates) > 0 {
			ds.generator.trace("Skipping delta computation for resource because there are dependent updates pending",
				"typeUrl", typeURL, "dependent", dependent)
			return true
		}
	}
	return false
}

func (s *Server) applyEnvoyExtensions(resources *xdscommon.IndexedResources, cfgSnap *proxycfg.ConfigSnapshot, node *envoy_config_core_v3.Node) (*xdscommon.IndexedResources, error) {
	var err error
	envoyVersion := xdscommon.DetermineEnvoyVersionFromNode(node)
	misoVersion, err := goversion.NewVersion(version.Version)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to parse OpenMiso version")
	}

	serviceConfigs := extensionruntime.GetRuntimeConfigurations(cfgSnap)
	for _, cfgs := range serviceConfigs {
		for i := range cfgs {
			cfg := cfgs[i]
			resources, err = validateAndApplyEnvoyExtension(s.Logger, cfgSnap, resources, &cfg, envoyVersion, misoVersion)
			if err != nil {
				return nil, err
			}
		}
	}

	return resources, nil
}

// extensionMetricLabels returns the labels of the metrics of one extension.
func extensionMetricLabels(name string, cfgSnap *proxycfg.ConfigSnapshot, err error) []metrics.Label {
	return []metrics.Label{
		{Name: "extension", Value: name},
		{Name: "version", Value: "builtin/" + version.Version},
		{Name: extLabelService, Value: cfgSnap.Service},
		{Name: extLabelPartition, Value: cfgSnap.ProxyID.PartitionOrDefault()},
		{Name: extLabelNamespace, Value: cfgSnap.ProxyID.NamespaceOrDefault()},
		{Name: "error", Value: strconv.FormatBool(err != nil)},
	}
}

// checkExtensionVersions checks the Envoy and the OpenMiso version constraints
// of an extension. It returns skip=true when the extension does not apply. It
// returns an error only for a required extension with a constraint that does
// not parse.
func checkExtensionVersions(logger *slog.Logger, errorParams []interface{}, ext api.EnvoyExtension, svcName string, envoyVersion, misoVersion *goversion.Version) (bool, error) {
	skip, err := checkExtensionVersion(logger, errorParams, ext, svcName, "Envoy", ext.EnvoyVersion, envoyVersion)
	if skip || err != nil {
		return skip, err
	}
	return checkExtensionVersion(logger, errorParams, ext, svcName, "OpenMiso", ext.MisoVersion, misoVersion)
}

// checkExtensionVersion checks one version constraint of an extension. product
// is "Envoy" or "OpenMiso", and v is the version of that product.
func checkExtensionVersion(logger *slog.Logger, errorParams []interface{}, ext api.EnvoyExtension, svcName, product, constraint string, v *goversion.Version) (bool, error) {
	if constraint == "" {
		return false, nil
	}
	c, err := goversion.NewConstraint(constraint)
	if err != nil {
		logExtensionFailure(logger, ext.Required, "failed to parse "+product+" extension version constraint", errorParams...)
		if ext.Required {
			return true, status.Errorf(codes.InvalidArgument,
				"failed to parse %s version constraint for extension %q for service %q", product, ext.Name, svcName)
		}
		return true, nil
	}
	if !c.Check(v) {
		logger.Info("skipping envoy extension due to "+product+" version constraint violation", errorParams...)
		return true, nil
	}
	return false, nil
}

// The label names and the metric prefix of the Envoy extension metrics.
const (
	extLabelService   = "service"
	extLabelPartition = "partition"
	extLabelNamespace = "namespace"
	extMetricPrefix   = "envoy_extension"
)

func validateAndApplyEnvoyExtension(logger *slog.Logger, cfgSnap *proxycfg.ConfigSnapshot, resources *xdscommon.IndexedResources, runtimeConfig *extensioncommon.RuntimeConfig, envoyVersion, misoVersion *goversion.Version) (*xdscommon.IndexedResources, error) {
	ext := runtimeConfig.EnvoyExtension
	svc := runtimeConfig.ServiceName
	errorParams := []interface{}{
		"extension", ext.Name,
		extLabelService, svc.Name,
		extLabelNamespace, svc.Namespace,
		extLabelPartition, svc.Partition,
	}

	skip, err := checkExtensionVersions(logger, errorParams, ext, svc.Name, envoyVersion, misoVersion)
	if err != nil {
		return nil, err
	}
	if skip {
		return resources, nil
	}
	return runEnvoyExtension(logger, errorParams, cfgSnap, resources, runtimeConfig)
}

// runEnvoyExtension constructs, validates and applies one extension, and
// records a metric for each step. When a step fails, it returns the error for
// a required extension. For an extension that is not required, it returns the
// resources without a change.
func runEnvoyExtension(logger *slog.Logger, errorParams []interface{}, cfgSnap *proxycfg.ConfigSnapshot, resources *xdscommon.IndexedResources, runtimeConfig *extensioncommon.RuntimeConfig) (*xdscommon.IndexedResources, error) {
	ext := runtimeConfig.EnvoyExtension
	svcName := runtimeConfig.ServiceName.Name
	now := time.Now()
	extender, err := envoyextensions.ConstructExtension(ext)
	metrics.MeasureSinceWithLabels([]string{extMetricPrefix, "validate_arguments"}, now, extensionMetricLabels(ext.Name, cfgSnap, err))
	if err != nil {
		return extensionStepFailed(logger, ext.Required, resources, errorParams, err, "failed to construct extension",
			status.Errorf(codes.InvalidArgument, "failed to construct extension %q for service %q", ext.Name, svcName))
	}

	now = time.Now()
	err = extender.Validate(runtimeConfig)
	metrics.MeasureSinceWithLabels([]string{extMetricPrefix, "validate"}, now, extensionMetricLabels(ext.Name, cfgSnap, err))
	if err != nil {
		return extensionStepFailed(logger, ext.Required, resources, errorParams, err, "failed to validate extension arguments",
			status.Errorf(codes.InvalidArgument, "failed to validate arguments for extension %q for service %q", ext.Name, svcName))
	}

	now = time.Now()
	patched, err := applyEnvoyExtension(extender, resources, runtimeConfig)
	metrics.MeasureSinceWithLabels([]string{extMetricPrefix, "extend"}, now, extensionMetricLabels(ext.Name, cfgSnap, err))
	if err != nil {
		return extensionStepFailed(logger, ext.Required, resources, errorParams, err, "failed to apply envoy extension",
			status.Errorf(codes.InvalidArgument, "failed to patch xDS resources in the %q extension: %v", ext.Name, err))
	}
	return patched, nil
}

// extensionStepFailed logs a failed step of an extension. It returns requiredErr
// for a required extension. For an extension that is not required, it returns
// the resources without a change.
func extensionStepFailed(logger *slog.Logger, required bool, resources *xdscommon.IndexedResources, errorParams []interface{}, err error, msg string, requiredErr error) (*xdscommon.IndexedResources, error) {
	logExtensionFailure(logger, required, msg, append(errorParams, "error", err)...)
	if required {
		return nil, requiredErr
	}
	return resources, nil
}

// logExtensionFailure logs a failure of an extension. It uses the error level
// for a required extension and the warning level for other extensions.
func logExtensionFailure(logger *slog.Logger, required bool, msg string, params ...interface{}) {
	if required {
		logger.Error(msg, params...)
		return
	}
	logger.Warn(msg, params...)
}

// applyEnvoyExtension checks if the extension can apply. If it can, the function
// applies it.
//
// The function applies the extension to a copy of the IndexedResources. A
// non-required extension can change a resource and then fail. The copy
// prevents a partial change: IndexedResources and its proto messages are
// references, and a non-required extension does not stop the xDS updates.
//
// When the extension applies, the function returns the changed copy. If not, it
// returns the original and an error. So a loop can apply extensions and
// report the failures of non-required extensions at the same time.
func applyEnvoyExtension(extender extensioncommon.EnvoyExtender, resources *xdscommon.IndexedResources, runtimeConfig *extensioncommon.RuntimeConfig) (r *xdscommon.IndexedResources, e error) {
	// Do not panic when an extension fails.
	defer func() {
		if err := recover(); err != nil {
			r = resources
			e = fmt.Errorf("attempt to apply Envoy extension %q caused an unexpected panic: %v",
				runtimeConfig.EnvoyExtension.Name, err)
		}
	}()

	// First, check if the extension can apply in this environment. Do this before
	// the copy of the indexed resources, because the copy is expensive.
	if !extender.CanApply(runtimeConfig) {
		return resources, nil
	}

	newResources, err := extender.Extend(xdscommon.Clone(resources), runtimeConfig)
	if err != nil {
		return resources, err
	}

	return newResources, nil
}

// https://www.envoyproxy.io/docs/envoy/latest/api-docs/xds_protocol#eventual-consistency-considerations
func xDSUpdateOrder() []xDSUpdateOperation {
	return []xDSUpdateOperation{
		// 1. Send the SDS updates (if any) here. This is safe.
		{TypeURL: xdscommon.SecretType, Upsert: true},
		// 2. Send the CDS updates (if any) before the types that follow.
		{TypeURL: xdscommon.ClusterType, Upsert: true},
		// 3. EDS updates (if any) must arrive after CDS updates for the respective clusters.
		{TypeURL: xdscommon.EndpointType, Upsert: true},
		// 4. Send the LDS updates after the related CDS and EDS updates.
		{TypeURL: xdscommon.ListenerType, Upsert: true, Remove: true},
		// 5. RDS updates related to the newly added listeners must arrive after CDS/EDS/LDS updates.
		{TypeURL: xdscommon.RouteType, Upsert: true, Remove: true},
		// 6. (NOT IN THE SERVER YET) Send the VHDS updates (if any) of the new
		// RouteConfigurations after the RDS updates.
		// {},
		// 7. Then remove the old CDS clusters, their EDS endpoints (that nothing uses
		// now) and the old SDS secrets.
		{TypeURL: xdscommon.ClusterType, Remove: true},
		{TypeURL: xdscommon.EndpointType, Remove: true},
		{TypeURL: xdscommon.SecretType, Remove: true},
		// The server can send the xDS updates in any order in two cases. In the
		// first case, there are no new clusters, routes or listeners. In the
		// second case, traffic can stop for a short time.
		// Envoy warms the listeners of LDS updates before they get traffic: it gets
		// the related routes through RDS, if configured. Envoy also warms the
		// clusters when it adds, removes or changes them. But Envoy does not warm
		// the routes. So the server must send the clusters of a route before
		// the route update.
	}
}

type xDSUpdateOperation struct {
	TypeURL string
	Upsert  bool
	Remove  bool
}

func (op *xDSUpdateOperation) errorLogNameReplyPrefix() string {
	switch {
	case op.Upsert && op.Remove:
		return "upsert/remove "
	case op.Upsert:
		return "upsert "
	case op.Remove:
		return "remove "
	default:
		return ""
	}
}

type xDSDeltaChild struct {
	// childType is the type that Envoy keeps in this type. An upsert of THIS
	// type can make the server send the related resources of the child again.
	childType *xDSDeltaType

	// childrenNames is map of parent resource names to a list of associated child resource
	// names.
	childrenNames map[string][]string
}

type xDSDeltaType struct {
	generator *ResourceGenerator
	stream    ADSDeltaStream
	typeURL   string
	// allowEmptyKinds are the proxy kinds that can get an empty list of
	// this type.
	allowEmptyKinds []structs.ServiceKind

	// deltaChild contains data for an xDS child type if there is one.
	// For example, endpoints are a child type of clusters.
	deltaChild *xDSDeltaChild

	// registered tells if the proxy requested this type one time or more.
	registered bool

	// wildcard tells that the proxy requested all the resources of this type.
	// The type ignores subscribe and unsubscribe.
	wildcard bool

	// sentToEnvoyOnce is true after we've sent one response to envoy.
	sentToEnvoyOnce bool

	// subscriptions is the set of the Envoy resources that the proxy subscribes
	// to now. When wildcard is true, the set is empty.
	subscriptions map[string]struct{}

	// resourceVersions is the current view of CONFIRMED/ACKed updates to
	// envoy's view of the loaded resources.
	//
	// name => version
	resourceVersions map[string]string

	// pendingUpdates is a set of un-ACKed updates to the 'resourceVersions'
	// map. Once we get an ACK from envoy we'll update the resourceVersions map
	// and strike the entry from this map.
	//
	// nonce -> name -> {version}
	pendingUpdates map[string]map[string]PendingUpdate
}

func (t *xDSDeltaType) subscribed(name string) bool {
	if t.wildcard {
		return true
	}
	_, subscribed := t.subscriptions[name]
	return subscribed
}

// PendingUpdate is an un-ACKed change of one resource.
type PendingUpdate struct {
	Remove  bool
	Version string
}

func newDeltaType(
	generator *ResourceGenerator,
	stream ADSDeltaStream,
	typeURL string,
	allowEmptyKinds []structs.ServiceKind,
) *xDSDeltaType {
	return &xDSDeltaType{
		generator:        generator,
		stream:           stream,
		typeURL:          typeURL,
		allowEmptyKinds:  allowEmptyKinds,
		subscriptions:    make(map[string]struct{}),
		resourceVersions: make(map[string]string),
		pendingUpdates:   make(map[string]map[string]PendingUpdate),
	}
}

// Recv handles new discovery requests from envoy.
//
// Returns true the first time a type receives a request.
func (t *xDSDeltaType) Recv(req *envoy_discovery_v3.DeltaDiscoveryRequest) deltaRecvResponse {
	if t == nil {
		return deltaRecvUnknownType // not something we care about
	}
	logger := t.generator.Logger.With("typeUrl", t.typeURL)

	registeredThisTime := false
	if !t.registered {
		// The type is in wildcard mode when the first request of the type has
		// an empty resource_names_subscribe list.
		t.wildcard = len(req.ResourceNamesSubscribe) == 0
		t.registered = true
		registeredThisTime = true
	}

	// Envoy sends a DeltaDiscoveryRequest in these cases:
	//
	// - The first message of an xDS gRPC stream.
	// - An ACK or a NACK of a DeltaDiscoveryResponse. Then response_nonce
	//   has the nonce of the response. A NACK has error_detail, an ACK
	//   does not.
	// - A request from the client that adds or removes names in the
	//   resource_names set. Then response_nonce is empty.
	//
	// A DeltaDiscoveryRequest has two independent roles. A request can
	// have one of the roles or the two roles:

	if req.ResponseNonce != "" {
		// [2] An ACK or a NACK of a resource update from the server, with
		// response_nonce. A NACK has error_detail.
		if req.ErrorDetail != nil {
			logger.Error("got error response from envoy proxy", "nonce", req.ResponseNonce,
				"error", status.ErrorProto(req.ErrorDetail))
			t.nack(req.ResponseNonce)
			return deltaRecvResponseNack
		}
		logging.Trace(t.generator.logCtx, logger, "got ok response from envoy proxy", "nonce", req.ResponseNonce)
		t.ack(req.ResponseNonce)
	}

	if registeredThisTime && len(req.InitialResourceVersions) > 0 {
		t.setInitialResourceVersions(logger, req.InitialResourceVersions)
	}

	if !t.wildcard {
		// [1] The list of resources that the client now wants or does not
		// want (resource_names_subscribe and resource_names_unsubscribe).
		t.updateSubscriptions(logger, req)
	}

	if registeredThisTime {
		return deltaRecvNewSubscription
	}
	return deltaRecvResponseAck
}

// setInitialResourceVersions records the versions that Envoy has.
//
// The first message of a type_url on a gRPC stream that connects again has
// a third role:
//
// [3] The list of the resources (and their versions) that the client
// has, in the initial_resource_versions field.
func (t *xDSDeltaType) setInitialResourceVersions(logger *slog.Logger, versions map[string]string) {
	logging.Trace(t.generator.logCtx, logger, "setting initial resource versions for stream",
		"resources", versions)
	t.resourceVersions = versions
	if !t.wildcard {
		for k := range versions {
			t.subscriptions[k] = struct{}{}
		}
	}
}

// updateSubscriptions applies the subscribe and unsubscribe lists of a
// request.
func (t *xDSDeltaType) updateSubscriptions(logger *slog.Logger, req *envoy_discovery_v3.DeltaDiscoveryRequest) {
	for _, name := range req.ResourceNamesSubscribe {
		t.subscribe(logger, name)
	}

	for _, name := range req.ResourceNamesUnsubscribe {
		if _, ok := t.subscriptions[name]; !ok {
			continue
		}
		delete(t.subscriptions, name)
		logging.Trace(t.generator.logCtx, logger, "unsubscribing resource for stream", "resource", name)
		// NOTE: the usual comparison of differences cleans up resourceVersions.
	}
}

// subscribe adds a resource to the subscriptions.
//
// A resource_names_subscribe field can contain names that the client
// subscribes to already, with the newest versions. But the server must
// still send those resources in the response: the client can have
// "forgotten" them, although it is still subscribed.
//
// NOTE: the server must send all the resources of
// resource_names_subscribe, also when it thinks that the client has their
// newest versions. The client can drop them and then want them again,
// before it sends the unsubscribe message.
//
// So this function ALWAYS clears the version. Then the comparison
// sends the value.
func (t *xDSDeltaType) subscribe(logger *slog.Logger, name string) {
	_, alreadySubscribed := t.subscriptions[name]
	t.subscriptions[name] = struct{}{}

	// Reset the tracked version so we force a reply.
	if _, alreadyTracked := t.resourceVersions[name]; alreadyTracked {
		t.resourceVersions[name] = ""
	}

	// Some xDS types are children of other types. When Envoy subscribes to a
	// parent, the data of the children of the parent is gone.
	if t.deltaChild != nil && t.deltaChild.childType.registered {
		for _, childName := range t.deltaChild.childrenNames[name] {
			t.ensureChildResend(name, childName)
		}
	}

	if alreadySubscribed {
		logging.Trace(t.generator.logCtx, logger, "re-subscribing resource for stream", "resource", name)
	} else {
		logging.Trace(t.generator.logCtx, logger, "subscribing resource for stream", "resource", name)
	}
}

func (t *xDSDeltaType) ack(nonce string) {
	pending, ok := t.pendingUpdates[nonce]
	if !ok {
		return
	}

	for name, obj := range pending {
		if obj.Remove {
			delete(t.resourceVersions, name)
			continue
		}

		t.resourceVersions[name] = obj.Version
	}
	t.sentToEnvoyOnce = true
	delete(t.pendingUpdates, nonce)
}

func (t *xDSDeltaType) nack(nonce string) {
	delete(t.pendingUpdates, nonce)
}

func (t *xDSDeltaType) SendIfNew(
	kind structs.ServiceKind,
	currentVersions map[string]string, // type => name => version (as consul knows right now)
	resourceMap *xdscommon.IndexedResources,
	nonce *uint64,
	upsert, remove bool,
) error {
	if t == nil || !t.registered {
		return nil
	}

	// Wait for the ACK of the last update of this type before the next update.
	if len(t.pendingUpdates) > 0 {
		return nil
	}

	logger := t.generator.Logger.With("typeUrl", t.typeURL)

	allowEmpty := slices.Contains(t.allowEmptyKinds, kind)

	// Ignore an empty list of resources: it shows that there is no data yet.
	// Before, this caused a bug: with zero healthy endpoints for an upstream,
	// Envoy waited for the EDS response and stopped. Now the server sends an
	// explicit empty LoadAssignment for the cluster, not a bad empty resource.
	if len(currentVersions) == 0 && !allowEmpty {
		// Nothing to send yet
		return nil
	}

	resp, updates, err := t.createDeltaResponse(currentVersions, resourceMap, upsert, remove)
	if err != nil {
		return err
	}

	if resp == nil {
		return nil
	}

	*nonce++
	resp.Nonce = fmt.Sprintf("%08x", *nonce)

	t.generator.logTraceResponse("Incremental xDS v3", resp)

	logging.Trace(t.generator.logCtx, logger, "sending response", "nonce", resp.Nonce)
	if err := t.stream.Send(resp); err != nil {
		return err
	}
	logging.Trace(t.generator.logCtx, logger, "sent response", "nonce", resp.Nonce)

	t.recordChildren(updates, resourceMap)
	t.pendingUpdates[resp.Nonce] = updates
	return nil
}

// recordChildren records the children of the updated parents, and makes sure
// that the server sends the children again.
//
// Some xDS types are children of other types. After an update of a parent,
// the server MUST send new data for all its children. Envoy does NOT
// subscribe to the child data again after a parent update.
//
// Note: this does not check if the proxy registered deltaChild.childType. The server
// sends the parent types before the child types, so the first send of a
// parent occurs before the child type has subscriptions.
func (t *xDSDeltaType) recordChildren(updates map[string]PendingUpdate, resourceMap *xdscommon.IndexedResources) {
	if t.deltaChild == nil {
		return
	}
	for name := range updates {
		children, ok := resourceMap.ChildIndex[t.typeURL][name]
		if !ok {
			continue
		}
		// Capture the relevant child resource names on this pending update so
		// we can know the linked children if Envoy ever re-subscribes to the parent resource.
		t.deltaChild.childrenNames[name] = children

		for _, childName := range children {
			t.ensureChildResend(name, childName)
		}
	}
}

func (t *xDSDeltaType) createDeltaResponse(
	currentVersions map[string]string, // name => version (as consul knows right now)
	resourceMap *xdscommon.IndexedResources,
	upsert, remove bool,
) (*envoy_discovery_v3.DeltaDiscoveryResponse, map[string]PendingUpdate, error) {
	// compute difference
	var (
		hasRelevantUpdates bool
		updates            map[string]PendingUpdate
	)
	if t.wildcard {
		updates, hasRelevantUpdates = t.wildcardUpdates(currentVersions, upsert, remove)
	} else {
		updates, hasRelevantUpdates = t.subscribedUpdates(currentVersions, upsert)
	}

	if !hasRelevantUpdates && t.sentToEnvoyOnce {
		return nil, nil, nil
	}

	// now turn this into a disco response
	resp := &envoy_discovery_v3.DeltaDiscoveryResponse{
		// TODO(rb): put a value in SystemVersionInfo?
		TypeUrl: t.typeURL,
	}
	realUpdates := make(map[string]PendingUpdate)
	for name, obj := range updates {
		switch {
		case obj.Remove && remove:
			resp.RemovedResources = append(resp.RemovedResources, name)
			realUpdates[name] = PendingUpdate{Remove: true}
		case !obj.Remove && upsert:
			res, err := t.deltaResource(resourceMap, name, obj.Version)
			if err != nil {
				return nil, nil, err
			}
			resp.Resources = append(resp.Resources, res)
			realUpdates[name] = obj
		}
	}

	return resp, realUpdates, nil
}

// wildcardUpdates returns the changes of a wildcard type. The bool tells if
// a change is relevant for the operation.
func (t *xDSDeltaType) wildcardUpdates(currentVersions map[string]string, upsert, remove bool) (map[string]PendingUpdate, bool) {
	hasRelevantUpdates := false
	updates := make(map[string]PendingUpdate)

	// First, find the resources to change or to delete.
	for name, envoyVers := range t.resourceVersions {
		currVers, ok := currentVersions[name]
		switch {
		case !ok:
			hasRelevantUpdates = hasRelevantUpdates || remove
			updates[name] = PendingUpdate{Remove: true}
		case currVers != envoyVers:
			hasRelevantUpdates = hasRelevantUpdates || upsert
			updates[name] = PendingUpdate{Version: currVers}
		}
	}

	// Now find new things
	for name, currVers := range currentVersions {
		if _, known := t.resourceVersions[name]; known {
			continue
		}
		hasRelevantUpdates = hasRelevantUpdates || upsert
		updates[name] = PendingUpdate{Version: currVers}
	}
	return updates, hasRelevantUpdates
}

// subscribedUpdates returns the changes of the subscribed resources of a type.
// The bool tells if a change is relevant for the operation.
func (t *xDSDeltaType) subscribedUpdates(currentVersions map[string]string, upsert bool) (map[string]PendingUpdate, bool) {
	hasRelevantUpdates := false
	updates := make(map[string]PendingUpdate)

	// First, find the resources to change or to delete.

	// Walk the list of things currently stored in envoy
	for name, envoyVers := range t.resourceVersions {
		if !t.subscribed(name) {
			continue
		}
		currVers, ok := currentVersions[name]
		if !ok || currVers == envoyVers {
			continue
		}
		hasRelevantUpdates = hasRelevantUpdates || upsert
		updates[name] = PendingUpdate{Version: currVers}
	}

	// Now find new things not in envoy yet
	for name := range t.subscriptions {
		if _, known := t.resourceVersions[name]; known {
			continue
		}
		if currVers, ok := currentVersions[name]; ok {
			updates[name] = PendingUpdate{Version: currVers}
			hasRelevantUpdates = hasRelevantUpdates || upsert
		}
	}
	return updates, hasRelevantUpdates
}

// deltaResource returns the discovery resource of one resource of the type.
func (t *xDSDeltaType) deltaResource(resourceMap *xdscommon.IndexedResources, name, resVersion string) (*envoy_discovery_v3.Resource, error) {
	resources, ok := resourceMap.Index[t.typeURL]
	if !ok {
		return nil, fmt.Errorf("unknown type url: %s", t.typeURL)
	}
	res, ok := resources[name]
	if !ok {
		return nil, fmt.Errorf("unknown name for type url %q: %s", t.typeURL, name)
	}
	anyRes, err := anypb.New(res)
	if err != nil {
		return nil, err
	}
	return &envoy_discovery_v3.Resource{
		Name:     name,
		Resource: anyRes,
		Version:  resVersion,
	}, nil
}

func (t *xDSDeltaType) ensureChildResend(parentName, childName string) {
	if !t.subscribed(childName) {
		return
	}
	child := t.deltaChild.childType
	_, acked := child.resourceVersions[childName]
	// An un-ACKed update of the child must not record a version when the ACK
	// comes. Envoy can drop the child data when the parent changes, so the ACK
	// does not prove that Envoy has the child.
	pending := child.forgetPendingUpdates(childName)
	if !acked && !pending {
		return
	}

	t.generator.trace(
		"triggering implicit update of resource",
		"typeUrl", t.typeURL,
		"resource", parentName,
		"childTypeUrl", t.deltaChild.childType.typeURL,
		"childResource", childName,
	)

	// resourceVersions tracks the last known version for this childName that Envoy
	// has ACKed. By setting this to empty it effectively tells us that Envoy does
	// not have any data for that child, and we need to re-send. A child with no
	// entry is new, and the next send includes it.
	if acked {
		child.resourceVersions[childName] = ""
	}
}

// forgetPendingUpdates removes a resource from each un-ACKed update. It tells
// if an un-ACKed update had the resource.
func (t *xDSDeltaType) forgetPendingUpdates(name string) bool {
	found := false
	for _, updates := range t.pendingUpdates {
		if _, ok := updates[name]; ok {
			delete(updates, name)
			found = true
		}
	}
	return found
}

func computeResourceVersions(resourceMap *xdscommon.IndexedResources) (map[string]map[string]string, error) {
	out := make(map[string]map[string]string)
	for typeURL, resources := range resourceMap.Index {
		m, err := hashResourceMap(resources)
		if err != nil {
			return nil, fmt.Errorf("failed to hash resources for %q: %w", typeURL, err)
		}
		out[typeURL] = m
	}
	return out, nil
}

func populateChildIndexMap(resourceMap *xdscommon.IndexedResources) error {
	// LDS and RDS have a more complicated relationship.
	for name, res := range resourceMap.Index[xdscommon.ListenerType] {
		listener, ok := res.(*envoy_listener_v3.Listener)
		if !ok {
			return fmt.Errorf("listener %q has the type %T", name, res)
		}
		rdsRouteNames, err := extractRdsResourceNames(listener)
		if err != nil {
			return err
		}
		resourceMap.ChildIndex[xdscommon.ListenerType][name] = rdsRouteNames
	}

	// CDS and EDS share exact names.
	for name := range resourceMap.Index[xdscommon.ClusterType] {
		resourceMap.ChildIndex[xdscommon.ClusterType][name] = []string{name}
	}

	return nil
}

func hashResourceMap(resources map[string]proto.Message) (map[string]string, error) {
	m := make(map[string]string)
	for name, res := range resources {
		h, err := hashResource(res)
		if err != nil {
			return nil, fmt.Errorf("failed to hash resource %q: %w", name, err)
		}
		m[name] = h
	}
	return m, nil
}

// hashResource returns the SHA256 hash of the marshaled bytes of a resource.
func hashResource(res proto.Message) (string, error) {
	marshaller := proto.MarshalOptions{Deterministic: true}

	data, err := marshaller.Marshal(res)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
