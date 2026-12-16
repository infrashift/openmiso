// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"reflect"
	"runtime/debug"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

const (
	coalesceTimeout                    = 200 * time.Millisecond
	rootsWatchID                       = "roots"
	peeringTrustBundlesWatchID         = "peering-trust-bundles"
	leafWatchID                        = "leaf"
	peerTrustBundleIDPrefix            = "peer-trust-bundle:"
	intentionsWatchID                  = "intentions"
	serviceListWatchID                 = "service-list"
	peeringServiceListWatchID          = "peering-service-list:"
	federationStateListGatewaysWatchID = "federation-state-list-mesh-gateways"
	consulServerListWatchID            = "consul-server-list"
	datacentersWatchID                 = "datacenters"
	serviceResolversWatchID            = "service-resolvers"
	gatewayServicesWatchID             = "gateway-services"
	gatewayConfigWatchID               = "gateway-config"
	apiGatewayConfigWatchID            = "api-gateway-config"
	boundGatewayConfigWatchID          = "bound-gateway-config"
	inlineCertificateConfigWatchID     = "inline-certificate-config"
	fileSystemCertificateConfigWatchID = "file-system-certificate-config"
	routeConfigWatchID                 = "route-config"
	externalServiceIDPrefix            = "external-service:"
	serviceLeafIDPrefix                = "service-leaf:"
	serviceConfigIDPrefix              = "service-config:"
	serviceResolverIDPrefix            = "service-resolver:"
	serviceIntentionsIDPrefix          = "service-intentions:"
	intentionUpstreamsID               = "intention-upstreams"
	jwtProviderID                      = "jwt-provider"
	peerServersWatchID                 = "peer-servers"
	peeredUpstreamsID                  = "peered-upstreams"
	intentionUpstreamsDestinationID    = "intention-upstreams-destination"
	upstreamPeerWatchIDPrefix          = "upstream-peer:"
	exportedServiceListWatchID         = "exported-service-list"
	meshConfigEntryID                  = "mesh"
	// DestinationConfigEntryID is the prefix of the watch IDs of the config
	// entries of the destinations.
	DestinationConfigEntryID = "destination:"
	// DestinationGatewayID is the prefix of the watch IDs of the gateways of
	// the destinations.
	DestinationGatewayID             = "dest-gateway:"
	svcChecksWatchIDPrefix           = cachetype.ServiceHTTPChecksName + ":"
	preparedQueryIDPrefix            = string(structs.UpstreamDestTypePreparedQuery) + ":"
	defaultPreparedQueryPollInterval = 30 * time.Second
)

type stateConfig struct {
	logger                *slog.Logger
	source                *structs.QuerySource
	dataSources           DataSources
	dnsConfig             DNSConfig
	serverSNIFn           ServerSNIFunc
	intentionDefaultAllow bool
}

// state holds all the state that keeps the config of a registered
// connect-proxy service. After a change to a proxy registration, the manager
// discards the whole state and makes a new one.
type state struct {
	source          ProxySource
	logger          *slog.Logger
	serviceInstance serviceInstance
	handler         kindHandler

	// Watch sets cancel. Close calls it to stop the goroutine that Watch
	// started.
	cancel context.CancelFunc

	// Close sets failedFlag to 1 (atomically) when run exits because a data
	// source cannot recover. Read it with failed.
	failedFlag int32

	ch     chan UpdateEvent
	snapCh chan ConfigSnapshot
	reqCh  chan chan *ConfigSnapshot
	doneCh chan struct{}

	rateLimiter *rate.Limiter
}

func (s *state) stoppedRunning() bool {
	select {
	case <-s.doneCh:
		return true
	default:
		return false
	}
}

// failed returns whether run exited because a data source is in an
// irrecoverable state.
func (s *state) failed() bool {
	return atomic.LoadInt32(&s.failedFlag) == 1
}

// DNSConfig holds the DNS domains of the agent.
type DNSConfig struct {
	Domain    string
	AltDomain string
}

// ServerSNIFunc returns the SNI of a server node.
//
// semscope: allow(NASA-P10-09) the TLS configurator gives this function.
type ServerSNIFunc func(dc, nodeName string) string

type serviceInstance struct {
	kind            structs.ServiceKind
	service         string
	proxyID         ProxyID
	address         string
	port            int
	meta            map[string]string
	taggedAddresses map[string]structs.ServiceAddress
	proxyCfg        structs.ConnectProxyConfig
	token           string
}

func copyProxyConfig(ns *structs.NodeService) structs.ConnectProxyConfig {
	if ns == nil {
		return structs.ConnectProxyConfig{}
	}

	proxyCfg := *(&ns.Proxy).DeepCopy()

	// A change to these is safe, because the code copied them above
	for idx := range proxyCfg.Upstreams {
		us := &proxyCfg.Upstreams[idx]
		if us.DestinationType != structs.UpstreamDestTypePreparedQuery {
			// The default target namespace and partition of an upstream are those
			// of the proxy. This prevents more complex logic in many other places.
			// It also makes the upstreams easier to track: the maps of the
			// watched upstream IDs remove the duplicates.
			if us.DestinationPartition == "" {
				proxyCfg.Upstreams[idx].DestinationPartition = ns.PartitionOrDefault()
			}
			if us.DestinationNamespace == "" {
				proxyCfg.Upstreams[idx].DestinationNamespace = ns.NamespaceOrDefault()
			}

			// If PeerName is not empty, DestinationPartition is the local
			// Partition of the Peer. DestinationNamespace is the Namespace in the
			// remote peer.
			if us.DestinationPeer == "" {
				proxyCfg.Upstreams[idx].DestinationPeer = ns.PeerName
			}
		}
	}

	return proxyCfg
}

// newState fills the state struct with copies of the related fields of the
// NodeService and Token. A separate goroutine can use the copies later, with no
// races on the NodeService. This is important for the maps and slices.
//
// Set the necessary dependencies of the returned state before a call to Watch.
func newState(id *ProxyID, ns *structs.NodeService, source ProxySource, token string, config *stateConfig, rateLimiter *rate.Limiter) (*state, error) {
	// The value 10 is almost arbitrary. It lets the 3 mandatory watches and
	// some upstream watches send their first messages in parallel. Then the
	// loops of the data sources do not block. A short block is not a problem,
	// so a larger buffer for many upstreams is not necessary. But in most usual
	// cases, this buffer prevents a block.
	ch := make(chan UpdateEvent, 10)

	s := newServiceInstanceFromNodeService(id, ns, token)

	handler, err := newKindHandler(config, &s, ch)
	if err != nil {
		return nil, err
	}

	return &state{
		source:          source,
		logger:          config.logger.With("proxy", s.proxyID, "kind", s.kind),
		serviceInstance: s,
		handler:         handler,
		ch:              ch,
		snapCh:          make(chan ConfigSnapshot, 1),
		reqCh:           make(chan chan *ConfigSnapshot, 1),
		doneCh:          make(chan struct{}),
		rateLimiter:     rateLimiter,
	}, nil
}

func newKindHandler(config *stateConfig, s *serviceInstance, ch chan UpdateEvent) (kindHandler, error) {
	var handler kindHandler
	h := handlerState{stateConfig: *config, serviceInstance: *s, ch: ch}

	switch s.kind {
	case structs.ServiceKindConnectProxy:
		handler = &handlerConnectProxy{handlerState: h}
	case structs.ServiceKindTerminatingGateway:
		h.logger = logging.Named(config.logger, logging.TerminatingGateway)
		handler = &handlerTerminatingGateway{handlerState: h}
	case structs.ServiceKindMeshGateway:
		h.logger = logging.Named(config.logger, logging.MeshGateway)
		handler = &handlerMeshGateway{handlerState: h}
	case structs.ServiceKindIngressGateway:
		handler = &handlerIngressGateway{handlerState: h}
	case structs.ServiceKindAPIGateway:
		handler = &handlerAPIGateway{handlerState: h}
	default:
		return nil, errors.New("not a connect-proxy, terminating-gateway, mesh-gateway, or ingress-gateway")
	}

	return handler, nil
}

func newServiceInstanceFromNodeService(id *ProxyID, ns *structs.NodeService, token string) serviceInstance {
	proxyCfg := copyProxyConfig(ns)

	taggedAddresses := make(map[string]structs.ServiceAddress)
	for k, v := range ns.TaggedAddresses {
		taggedAddresses[k] = v
	}

	meta := make(map[string]string)
	for k, v := range ns.Meta {
		meta[k] = v
	}

	return serviceInstance{
		kind:            ns.Kind,
		service:         ns.Service,
		proxyID:         *id,
		address:         ns.Address,
		port:            ns.Port,
		meta:            meta,
		taggedAddresses: taggedAddresses,
		proxyCfg:        proxyCfg,
		token:           token,
	}
}

type kindHandler interface {
	initialize(ctx context.Context) (ConfigSnapshot, error)
	handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error
}

// Watch starts the watches on all the necessary cache data of the current proxy
// registration. It returns a chan that gives the updates of the ConfigSnapshot.
// The chan closes when the state closes.
func (s *state) Watch() (<-chan ConfigSnapshot, error) {
	var ctx context.Context
	ctx, s.cancel = context.WithCancel(context.Background())

	snap, err := s.handler.initialize(ctx)
	if err != nil {
		s.cancel()
		return nil, err
	}

	go s.run(ctx, &snap)

	return s.snapCh, nil
}

// Close discards the state and stops its watches. It stops the
// watches also when the run loop stopped before, because the cancel function
// has no effect after the first call.
func (s *state) Close(failed bool) {
	if s.cancel != nil {
		s.cancel()
	}
	if s.stoppedRunning() {
		return
	}
	if failed {
		atomic.StoreInt32(&s.failedFlag, 1)
	}
}

type handlerState struct {
	stateConfig     // TODO: un-embed
	serviceInstance // TODO: un-embed
	ch              chan UpdateEvent
}

func newConfigSnapshotFromServiceInstance(s *serviceInstance, config *stateConfig) ConfigSnapshot {
	// TODO: use serviceInstance type in ConfigSnapshot
	return ConfigSnapshot{
		Kind:                  s.kind,
		Service:               s.service,
		ProxyID:               s.proxyID,
		Address:               s.address,
		Port:                  s.port,
		ServiceMeta:           s.meta,
		TaggedAddresses:       s.taggedAddresses,
		Proxy:                 s.proxyCfg,
		Datacenter:            config.source.Datacenter,
		Locality:              GatewayKey{Datacenter: config.source.Datacenter, Partition: s.proxyID.PartitionOrDefault()},
		ServerSNIFn:           config.serverSNIFn,
		IntentionDefaultAllow: config.intentionDefaultAllow,
	}
}

func (s *state) run(ctx context.Context, snap *ConfigSnapshot) {
	// Add a recover here so than any panics do not make their way up
	// into the server / agent.
	defer func() {
		// Stop the watches when the loop stops for any cause. Before, the
		// watches did not stop after a panic.
		if s.cancel != nil {
			s.cancel()
		}
		if r := recover(); r != nil {
			s.logger.Error("unexpected panic while running proxycfg",
				"node", s.serviceInstance.proxyID.NodeName,
				"service", s.serviceInstance.proxyID.ServiceID,
				"message", r,
				"stacktrace", string(debug.Stack()))
		}
	}()
	s.unsafeRun(ctx, snap)
}

func (s *state) unsafeRun(ctx context.Context, snap *ConfigSnapshot) {
	// Close the done channel to show that this whole state gets no more
	// updates.
	defer close(s.doneCh)
	// Close the channel that Watch returns. Then the consumers stop their
	// watches and clean up their goroutines. Do it here, not in Close: this
	// routine sends on this chan, and a close from another goroutine can cause
	// a panic.
	defer close(s.snapCh)

	l := &runLoop{s: s, snap: snap, sendCh: make(chan struct{})}
	running := true
	for running {
		running = l.step(ctx)
	}
}

// runLoop holds the variables of the run loop of a state.
type runLoop struct {
	s    *state
	snap *ConfigSnapshot

	// sendCh gets a message when the coalesce timer fires. A time.Timer alone
	// cannot tell a stopped timer from a timer that waits, so the timer sends
	// on this channel.
	sendCh chan struct{}

	// coalesceTimer is not nil while a send waits.
	coalesceTimer *time.Timer
}

// step handles one event. It returns false when the loop must stop.
func (l *runLoop) step(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case u := <-l.s.ch:
		return l.handleUpdate(ctx, u)
	case <-l.sendCh:
		// Let the next change start a send.
		l.coalesceTimer = nil
		l.send(ctx)
		return true
	case replyCh := <-l.s.reqCh:
		l.reply(ctx, replyCh)
		return true
	}
}

// handleUpdate gives the update u to the kind handler. When the snapshot is
// valid, it schedules a send. It returns false after a terminal error.
func (l *runLoop) handleUpdate(ctx context.Context, u UpdateEvent) bool {
	logging.Trace(ctx, l.s.logger, "Data source returned; handling snapshot update", "correlationID", u.CorrelationID)

	if IsTerminalError(u.Err) {
		l.s.logger.Error("Data source in an irrecoverable state; exiting", "error", u.Err, "correlationID", u.CorrelationID)
		l.s.Close(true)
		return false
	}

	if err := l.s.handler.handleUpdate(ctx, u, l.snap); err != nil {
		l.s.logger.Error("Failed to handle update from watch",
			"id", u.CorrelationID, "error", err,
		)
		return true
	}

	// When the snapshot is a valid config for a proxy, do not send it
	// immediately. A short timer waits for the updates of the other data
	// sources, and then one send gives them all.
	if l.snap.Valid() && l.coalesceTimer == nil {
		l.scheduleUpdate(ctx)
	}
	return true
}

// scheduleUpdate starts the coalesce timer. It waits for the larger of the
// delay of the rate limiter and coalesceTimeout.
func (l *runLoop) scheduleUpdate(ctx context.Context) {
	delay := max(l.s.rateLimiter.Reserve().Delay(), coalesceTimeout)
	sendCh := l.sendCh
	l.coalesceTimer = time.AfterFunc(delay, func() {
		// This runs in another goroutine, and the access to snap is racy
		// there. So it only signals the run loop.
		select {
		case sendCh <- struct{}{}:
		case <-ctx.Done():
		}
	})
}

// send gives a deep copy of the snapshot to the watchers. The copy keeps the
// later updates from a change to the embedded structs.
func (l *runLoop) send(ctx context.Context) {
	snapCopy := l.snap.Clone()
	select {
	case l.s.snapCh <- *snapCopy:
		logging.Trace(ctx, l.s.logger, "Delivered new snapshot to proxy config watchers")
	default:
		// A snapshot is in the buffer of snapCh. A send that blocks here can
		// cause a deadlock (see PR #9689). So try again soon, with a new timer.
		logging.Trace(ctx, l.s.logger, "Failed to deliver new snapshot to proxy config watchers")
		l.scheduleUpdate(ctx)
	}
}

// reply sends a deep copy of the snapshot on replyCh, or nil when the
// snapshot is not valid yet.
func (l *runLoop) reply(ctx context.Context, replyCh chan *ConfigSnapshot) {
	logging.Trace(ctx, l.s.logger, "A proxy config snapshot was requested")
	if !l.snap.Valid() {
		replyCh <- nil
		logging.Trace(ctx, l.s.logger, "The proxy's config snapshot is not valid yet")
		return
	}
	replyCh <- l.snap.Clone()
}

// CurrentSnapshot synchronously returns the current ConfigSnapshot if there is
// one ready. Before the state has all the necessary parts (both roots and
// leaf cert), it returns nil.
func (s *state) CurrentSnapshot() *ConfigSnapshot {
	// Make a chan for the response
	ch := make(chan *ConfigSnapshot, 1)

	select {
	case <-s.doneCh:
		return nil
	case s.reqCh <- ch:
	}

	// Wait for the response
	select {
	case <-s.doneCh:
		return nil
	case resp := <-ch:
		return resp
	}
}

// Changed returns true if the given NodeService changed a field that the
// config state watches, or if the token is different.
func (s *state) Changed(ns *structs.NodeService, token string) bool {
	if ns == nil {
		return true
	}

	proxyCfg := copyProxyConfig(ns)

	i := s.serviceInstance
	return ns.Kind != i.kind ||
		i.address != ns.Address ||
		i.port != ns.Port ||
		!reflect.DeepEqual(i.proxyCfg, proxyCfg) ||
		i.token != token
}

// hostnameEndpoints returns all CheckServiceNodes that have hostnames instead of IPs as the address.
// Envoy cannot resolve hostnames provided through EDS, so we exclusively use CDS for these clusters.
// If there is a mix of hostnames and addresses we exclusively use the hostnames, since clusters cannot discover
// services with both EDS and DNS.
func hostnameEndpoints(logger *slog.Logger, localKey GatewayKey, nodes structs.CheckServiceNodes) structs.CheckServiceNodes {
	var (
		hasIP       bool
		hasHostname bool
		resp        structs.CheckServiceNodes
	)

	for _, n := range nodes {
		// semscope: allow(NASA-P10-07) only the address is necessary here, not the port.
		_, addr, _ := n.BestAddress(!localKey.Matches(n.Node.Datacenter, n.Node.PartitionOrDefault()))
		if net.ParseIP(addr) != nil {
			hasIP = true
			continue
		}
		hasHostname = true
		resp = append(resp, n)
	}

	if hasHostname && hasIP {
		dc := nodes[0].Node.Datacenter
		sn := nodes[0].Service.CompoundServiceName()

		logger.Warn("service contains instances with mix of hostnames and IP addresses; only hostnames will be passed to Envoy",
			"dc", dc, "service", sn.String())
	}
	return resp
}

type gatewayWatchOpts struct {
	internalServiceDump InternalServiceDump
	notifyCh            chan UpdateEvent
	source              structs.QuerySource
	token               string
	key                 GatewayKey
	upstreamID          UpstreamID
}

func watchMeshGateway(ctx context.Context, opts *gatewayWatchOpts) error {
	var correlationID string
	if opts.upstreamID.Name == "" {
		correlationID = fmt.Sprintf("mesh-gateway:%s", opts.key.String())
	} else {
		correlationID = fmt.Sprintf("mesh-gateway:%s:%s", opts.key.String(), opts.upstreamID.String())
	}

	return opts.internalServiceDump.Notify(ctx, &structs.ServiceDumpRequest{
		Datacenter:     opts.key.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: opts.token},
		ServiceKind:    structs.ServiceKindMeshGateway,
		UseServiceKind: true,
		Source:         opts.source,
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(opts.key.Partition),
	}, correlationID, opts.notifyCh)
}
