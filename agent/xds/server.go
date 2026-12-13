// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	envoy_discovery_v3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"

	"github.com/infrashift/openmiso/envoyextensions/xdscommon"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/infrashift/openmiso/acl"
	external "github.com/infrashift/openmiso/agent/grpc-external"
	"github.com/infrashift/openmiso/agent/grpc-external/limiter"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// The names of the xDS server metrics.
const (
	metricSubsystem              = "server"
	metricStreams                = "streams"
	metricStreamsUnauthenticated = "streamsUnauthenticated"
	metricStreamDrained          = "streamDrained"
	metricStreamStart            = "streamStart"
)

// metricKey returns the key of an xDS server metric.
func metricKey(name string) []string {
	return []string{"xds", metricSubsystem, name}
}

// StatsGauges returns the gauge definitions of the xDS server.
func StatsGauges() []prometheus.GaugeDefinition {
	return []prometheus.GaugeDefinition{
		{
			Name: metricKey(metricStreams),
			Help: "Measures the number of active xDS streams handled by the server split by protocol version.",
		},
		{
			Name: metricKey(metricStreamsUnauthenticated),
			Help: "Counts the number of active xDS streams handled by the server that are unauthenticated because ACLs are not enabled or ACL tokens were missing.",
		},
	}
}

// StatsCounters returns the counter definitions of the xDS server.
func StatsCounters() []prometheus.CounterDefinition {
	return []prometheus.CounterDefinition{
		{
			Name: metricKey(metricStreamDrained),
			Help: "Counts the number of xDS streams that are drained when rebalancing the load between servers.",
		},
	}
}

// StatsSummaries returns the summary definitions of the xDS server.
func StatsSummaries() []prometheus.SummaryDefinition {
	return []prometheus.SummaryDefinition{
		{
			Name: metricKey(metricStreamStart),
			Help: "Measures the time in milliseconds after an xDS stream is opened until xDS resources are first generated for the stream.",
		},
	}
}

// ADSStream is a short name for this type.
type ADSStream = envoy_discovery_v3.AggregatedDiscoveryService_StreamAggregatedResourcesServer

const (
	// LocalAgentClusterName is the name of the local agent "cluster" in the
	// Envoy config. Note: a cluster name can be the same as a service name,
	// because we keep the cluster names and the service names the same. Then it
	// is easy to compare the metrics, without prefixes on the cluster names.
	//
	// A name that is less likely to be the same as a service name is better. But a
	// change can break upgrades: each Envoy must restart, because the name is no
	// longer the same as its cluster name. A change also changes the metrics, and
	// can break dashboards (for local agent traffic).
	//
	// If a user has a service with the name "local_agent", make this name
	// configurable.
	LocalAgentClusterName = "local_agent"

	// OriginalDestinationClusterName is the name of the passthrough cluster.
	// It sends transparently-proxied requests to their original destination
	// outside the mesh. In transparent proxy mode, this cluster lets
	// connections go to destinations that are not in the catalog.
	OriginalDestinationClusterName = "original-destination"

	// DefaultAuthCheckFrequency is the default value of
	// Server.AuthCheckFrequency, for when it is zero.
	DefaultAuthCheckFrequency = 5 * time.Minute
)

// ACLResolverFunc is a shim to resolve ACLs. The ACL checks are local to the
// agent and use private methods. So the agent package can give a simple shim
// that resolves ACLs, and this package does not depend on the agent.
// semscope: allow(NASA-P10-09) the agent package gives the ACL resolver
type ACLResolverFunc func(id string) (acl.Authorizer, error)

// ConfigFetcher is the interface that the agent gives to the xDS
// server to get the agent config. Now the server gets only one field
type ConfigFetcher interface {
	AdvertiseAddrLAN() string
}

// ProxyConfigSource is the interface xds.Server requires to consume proxy
// config updates.
type ProxyConfigSource interface {
	Watch(id structs.ServiceID, nodeName string, token string) (<-chan *proxycfg.ConfigSnapshot, limiter.SessionTerminatedChan, proxycfg.CancelFunc, error)
}

// Server is a gRPC server for the xDS requests of Envoy. Set all
// of its public members before the gRPC server starts.
//
// For a full description of the XDS protocol, see
// https://www.envoyproxy.io/docs/envoy/latest/api-docs/xds_protocol
type Server struct {
	NodeName     string
	Logger       hclog.Logger
	CfgSrc       ProxyConfigSource
	ResolveToken ACLResolverFunc
	CfgFetcher   ConfigFetcher

	// AuthCheckFrequency is the interval at which we check again the credentials
	// of a long-lived gRPC Stream after it starts. We use it only when the
	// stream is idle (when there was no recent DiscoveryRequest).
	AuthCheckFrequency time.Duration

	// ResourceMapMutateFn is only for the tests.
	//
	// semscope: allow(NASA-P10-09) a test hook that changes the resource map
	ResourceMapMutateFn func(resourceMap *xdscommon.IndexedResources)

	activeStreams *activeStreamCounters
}

// activeStreamCounters tracks various stream-related metrics.
// Requires that activeStreamCounters be a pointer field.
type activeStreamCounters struct {
	xDSv3           atomic.Uint64
	unauthenticated atomic.Uint64
}

// Increment increases the stream gauges, and returns the function that
// decreases them.
//
// semscope: allow(NASA-P10-09) the caller defers the returned function
func (c *activeStreamCounters) Increment(ctx context.Context) func() {
	// If there is no ACL token, increase the gauge. Without query options,
	// the stream has no token.
	token := ""
	if o, err := external.QueryOptionsFromContext(ctx); err == nil {
		token = o.Token
	}
	if token == "" {
		unauthn := c.unauthenticated.Add(1)
		metrics.SetGauge(metricKey(metricStreamsUnauthenticated), float32(unauthn))
	}

	// Historically there had been a "v2" version.
	labels := []metrics.Label{{Name: "version", Value: "v3"}}
	count := c.xDSv3.Add(1)
	metrics.SetGaugeWithLabels(metricKey(metricStreams), float32(count), labels)

	// Call this closure in a defer, to decrease the gauges after the stream closes.
	return func() {
		if token == "" {
			unauthn := c.unauthenticated.Add(^uint64(0))
			metrics.SetGauge(metricKey(metricStreamsUnauthenticated), float32(unauthn))
		}

		count := c.xDSv3.Add(^uint64(0))
		metrics.SetGaugeWithLabels(metricKey(metricStreams), float32(count), labels)
	}
}

// NewServer returns an xDS server.
func NewServer(
	nodeName string,
	logger hclog.Logger,
	cfgMgr ProxyConfigSource,
	resolveTokenSecret ACLResolverFunc,
	cfgFetcher ConfigFetcher,
) *Server {
	return &Server{
		NodeName:           nodeName,
		Logger:             logger,
		CfgSrc:             cfgMgr,
		ResolveToken:       resolveTokenSecret,
		CfgFetcher:         cfgFetcher,
		AuthCheckFrequency: DefaultAuthCheckFrequency,
		activeStreams:      &activeStreamCounters{},
	}
}

// StreamAggregatedResources implements
// envoy_discovery_v3.AggregatedDiscoveryServiceServer. This is the ADS endpoint which is
// the only xDS API we directly support for now.
//
// Deprecated: use DeltaAggregatedResources instead
func (s *Server) StreamAggregatedResources(_ ADSStream) error {
	return errors.New("not implemented")
}

// Register the XDS server handlers to the given gRPC server.
func (s *Server) Register(srv *grpc.Server) {
	envoy_discovery_v3.RegisterAggregatedDiscoveryServiceServer(srv, s)
}

func (s *Server) authenticate(ctx context.Context) (acl.Authorizer, error) {
	options, err := external.QueryOptionsFromContext(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "error fetching options from context: %v", err)
	}

	authz, err := s.ResolveToken(options.Token)
	switch {
	case acl.IsErrNotFound(err):
		return nil, status.Errorf(codes.Unauthenticated, "unauthenticated: %v", err)
	case acl.IsErrPermissionDenied(err):
		return nil, status.Error(codes.PermissionDenied, err.Error())
	case err != nil:
		return nil, status.Errorf(codes.Internal, "error resolving acl token: %v", err)
	}
	return authz, nil
}

// authorize checks the xDS request with the token in ctx. This check is
// not the same as in most interfaces. It does not check or filter
// each data item of the response. It makes sure that the token has `service:write`
// for the service ID of the request. That is the destination service for
// kind=ConnectProxy, or the gateway service for the other kinds.
// For this, agent/proxycfg must get data only with a token that has the same
// permissions, and must keep the data by proxy ID. We think that all data in
// the snapshot is already filtered. So this check can be shallow
// for all the data in a ConfigSnapshot.
func (s *Server) authorize(ctx context.Context, cfgSnap *proxycfg.ConfigSnapshot) error {
	if cfgSnap == nil {
		return status.Errorf(codes.Unauthenticated, "unauthenticated: no config snapshot")
	}

	authz, err := s.authenticate(ctx)
	if err != nil {
		return err
	}

	var authzContext acl.AuthorizerContext
	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		cfgSnap.ProxyID.FillAuthzContext(&authzContext)
		if err := authz.ToAllowAuthorizer().ServiceWriteAllowed(cfgSnap.Proxy.DestinationServiceName, &authzContext); err != nil {
			return status.Error(codes.PermissionDenied, err.Error())
		}
	case structs.ServiceKindMeshGateway, structs.ServiceKindTerminatingGateway, structs.ServiceKindIngressGateway, structs.ServiceKindAPIGateway:
		cfgSnap.ProxyID.FillAuthzContext(&authzContext)
		if err := authz.ToAllowAuthorizer().ServiceWriteAllowed(cfgSnap.Service, &authzContext); err != nil {
			return status.Error(codes.PermissionDenied, err.Error())
		}
	default:
		return status.Errorf(codes.Internal, "Invalid service kind")
	}

	// Authed OK!
	return nil
}
