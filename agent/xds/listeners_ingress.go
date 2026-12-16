// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/types"
)

// ingressUpstreamStatPrefix is the stat prefix of the shared gateway listeners.
const ingressUpstreamStatPrefix = "ingress_upstream_"

func (s *ResourceGenerator) makeIngressGatewayListeners(address string, cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message

	for listenerKey, upstreams := range cfgSnap.IngressGateway.Upstreams {
		listenerCfg, ok := cfgSnap.IngressGateway.Listeners[listenerKey]
		if !ok {
			return nil, fmt.Errorf("no listener config found for listener on proto/port %s/%d", listenerKey.Protocol, listenerKey.Port)
		}

		tlsContext, err := makeDownstreamTLSContextFromSnapshotListenerConfig(cfgSnap, listenerCfg)
		if err != nil {
			return nil, err
		}

		if listenerKey.Protocol == protocolTCP {
			// The upstreams slice always has 1 member or more. The code makes this
			// key and value pair only when the RPC returns a GatewayService.
			u := upstreams[0]
			uid := proxycfg.NewUpstreamID(&u)
			chain := cfgSnap.IngressGateway.DiscoveryChain[uid]
			if chain == nil {
				// Wait until a chain is present in the snapshot.
				continue
			}
			var tcp *gatewayTCPListener
			tcp, err = s.makeGatewayTCPListener(cfgSnap, address, &uid, &u, chain, tlsContext)
			if err != nil {
				return nil, err
			}
			resources = append(resources, tcp.listener)
			continue
		}

		listener, err := s.makeIngressSharedListener(cfgSnap, address, listenerKey, len(upstreams), tlsContext)
		if err != nil {
			return nil, err
		}
		resources = append(resources, listener)
	}

	return resources, nil
}

// gatewayTCPListener is the result of makeGatewayTCPListener.
type gatewayTCPListener struct {
	listener    *envoy_listener_v3.Listener
	useRDS      bool
	clusterName string
}

// makeGatewayTCPListener makes the listener of one upstream of a TCP listener
// of an ingress gateway or an API gateway.
func (s *ResourceGenerator) makeGatewayTCPListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	address string,
	uid *proxycfg.UpstreamID,
	u *structs.Upstream,
	chain *structs.CompiledDiscoveryChain,
	tlsContext *envoy_tls_v3.DownstreamTlsContext,
) (*gatewayTCPListener, error) {
	cfg := s.getAndModifyUpstreamConfigForListener(uid, u, chain)

	// Only HTTP services with a custom discovery chain use RDS (the Route Discovery
	// Service of Envoy).
	// TODO(freddy): Why can the upstream config change the protocol of the listener?
	useRDS := cfg.Protocol != protocolTCP && !chain.Default

	var clusterName string
	if !useRDS {
		// Without RDS, make a cluster name for the filter chain.
		// With RDS, the dynamic routes get the cluster names.
		target, err := simpleChainTarget(chain)
		if err != nil {
			return nil, err
		}
		clusterName = CustomizeClusterName(target.Name, chain)
	}

	filterName := fmt.Sprintf("%s.%s.%s.%s", chain.ServiceName, chain.Namespace, chain.Partition, chain.Datacenter)

	l := makeListener(&makeListenerOpts{
		name:       uid.EnvoyID(),
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       address,
		port:       u.LocalBindPort,
		direction:  envoy_core_v3.TrafficDirection_OUTBOUND,
		logger:     s.Logger,
	})

	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs:  &cfgSnap.Proxy.AccessLogs,
		routeName:   uid.EnvoyID(),
		useRDS:      useRDS,
		clusterName: clusterName,
		filterName:  filterName,
		protocol:    cfg.Protocol,
		tlsContext:  tlsContext,
	})
	if err != nil {
		return nil, err
	}
	l.FilterChains = []*envoy_listener_v3.FilterChain{
		filterChain,
	}
	return &gatewayTCPListener{listener: l, useRDS: useRDS, clusterName: clusterName}, nil
}

// makeIngressSharedListener makes the listener of an ingress gateway port
// that more than one upstream can share.
func (s *ResourceGenerator) makeIngressSharedListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	address string,
	listenerKey proxycfg.IngressListenerKey,
	upstreamCount int,
	tlsContext *envoy_tls_v3.DownstreamTlsContext,
) (*envoy_listener_v3.Listener, error) {
	listener, filterOpts := s.makeGatewaySharedListener(cfgSnap, address, listenerKey.Protocol, listenerKey.Port, listenerKey.RouteName())

	// Generate any filter chains needed for services with custom TLS certs
	// via SDS.
	sniFilterChains, err := makeSDSOverrideFilterChains(cfgSnap, listenerKey, filterOpts)
	if err != nil {
		return nil, err
	}
	if err := setSNIFilterChains(listener, sniFilterChains); err != nil {
		return nil, err
	}

	// Some services can have no SNI filter chain. If so, add a default
	// filter chain for them.
	if len(sniFilterChains) < upstreamCount {
		defaultChain, err := makeDefaultFilterChain(filterOpts, tlsContext)
		if err != nil {
			return nil, err
		}
		listener.FilterChains = append(listener.FilterChains, defaultChain)
	}
	return listener, nil
}

// makeGatewaySharedListener returns the listener and the filter options of a
// gateway port that more than one upstream can share.
func (s *ResourceGenerator) makeGatewaySharedListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	address, protocol string,
	port int,
	routeName string,
) (*envoy_listener_v3.Listener, *listenerFilterOpts) {
	// If multiple upstreams share this port, make a special listener for the protocol.
	listener := makeListener(&makeListenerOpts{
		name:       protocol,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       address,
		port:       port,
		direction:  envoy_core_v3.TrafficDirection_OUTBOUND,
		logger:     s.Logger,
	})
	filterOpts := &listenerFilterOpts{
		useRDS:           true,
		protocol:         protocol,
		filterName:       routeName,
		routeName:        routeName,
		cluster:          "",
		statPrefix:       ingressUpstreamStatPrefix,
		routePath:        "",
		httpAuthzFilters: nil,
		accessLogs:       &cfgSnap.Proxy.AccessLogs,
		logger:           s.Logger,
	}
	return listener, filterOpts
}

// setSNIFilterChains sets the SNI filter chains of a listener. When there are
// any, it also adds the TLS inspector.
func setSNIFilterChains(listener *envoy_listener_v3.Listener, chains []*envoy_listener_v3.FilterChain) error {
	if len(chains) > 0 {
		tlsInspector, err := makeTLSInspectorListenerFilter()
		if err != nil {
			return err
		}
		listener.ListenerFilters = []*envoy_listener_v3.ListenerFilter{tlsInspector}
	}
	listener.FilterChains = chains
	return nil
}

// makeDefaultFilterChain returns the filter chain for the services that have
// no SNI filter chain.
func makeDefaultFilterChain(filterOpts *listenerFilterOpts, tlsContext *envoy_tls_v3.DownstreamTlsContext) (*envoy_listener_v3.FilterChain, error) {
	defaultFilter, err := makeListenerFilter(filterOpts)
	if err != nil {
		return nil, err
	}

	transportSocket, err := makeDownstreamTLSTransportSocket(tlsContext)
	if err != nil {
		return nil, err
	}
	return &envoy_listener_v3.FilterChain{
		Filters: []*envoy_listener_v3.Filter{
			defaultFilter,
		},
		TransportSocket: transportSocket,
	}, nil
}

func makeDownstreamTLSContextFromSnapshotListenerConfig(cfgSnap *proxycfg.ConfigSnapshot, listenerCfg structs.IngressListener) (*envoy_tls_v3.DownstreamTlsContext, error) {
	var downstreamContext *envoy_tls_v3.DownstreamTlsContext

	tlsContext, err := makeCommonTLSContextFromSnapshotListenerConfig(cfgSnap, listenerCfg)
	if err != nil {
		return nil, err
	}

	if tlsContext != nil {
		// Configure alpn protocols on TLSContext
		tlsContext.AlpnProtocols = getAlpnProtocols(listenerCfg.Protocol)

		downstreamContext = &envoy_tls_v3.DownstreamTlsContext{
			CommonTlsContext:         tlsContext,
			RequireClientCertificate: &wrapperspb.BoolValue{Value: false},
		}
	}

	return downstreamContext, nil
}

func makeCommonTLSContextFromSnapshotListenerConfig(cfgSnap *proxycfg.ConfigSnapshot, listenerCfg structs.IngressListener) (*envoy_tls_v3.CommonTlsContext, error) {
	var tlsContext *envoy_tls_v3.CommonTlsContext

	// Enable connect TLS if the gateway or the listener enables it.
	gatewayTLSCfg := cfgSnap.IngressGateway.TLSConfig

	// A listener cannot _disable_ TLS when the gateway enables it. False is the
	// zero value of the struct field. So false and "not set" are the same.
	connectTLSEnabled := gatewayTLSCfg.Enabled ||
		(listenerCfg.TLS != nil && listenerCfg.TLS.Enabled)

	tlsCfg, err := resolveListenerTLSConfig(&gatewayTLSCfg, listenerCfg)
	if err != nil {
		return nil, err
	}

	if tlsCfg.SDS != nil {
		// Set up listener TLS from SDS
		tlsContext = makeCommonTLSContextFromGatewayTLSConfig(*tlsCfg)
	} else if connectTLSEnabled {
		tlsContext = makeCommonTLSContext(cfgSnap.Leaf(), cfgSnap.RootPEMs(), makeTLSParametersFromGatewayTLSConfig(*tlsCfg))
	}

	return tlsContext, nil
}

func resolveListenerTLSConfig(gatewayTLSCfg *structs.GatewayTLSConfig, listenerCfg structs.IngressListener) (*structs.GatewayTLSConfig, error) {
	var mergedCfg structs.GatewayTLSConfig

	resolvedSDSCfg, err := resolveListenerSDSConfig(gatewayTLSCfg.SDS, listenerCfg.TLS, listenerCfg.Port)
	if err != nil {
		return nil, err
	}

	mergedCfg.SDS = resolvedSDSCfg

	if gatewayTLSCfg != nil {
		mergedCfg.TLSMinVersion = gatewayTLSCfg.TLSMinVersion
		mergedCfg.TLSMaxVersion = gatewayTLSCfg.TLSMaxVersion
		mergedCfg.CipherSuites = gatewayTLSCfg.CipherSuites
	}

	if listenerCfg.TLS != nil {
		if listenerCfg.TLS.TLSMinVersion != types.TLSVersionUnspecified {
			mergedCfg.TLSMinVersion = listenerCfg.TLS.TLSMinVersion
		}
		if listenerCfg.TLS.TLSMaxVersion != types.TLSVersionUnspecified {
			mergedCfg.TLSMaxVersion = listenerCfg.TLS.TLSMaxVersion
		}
		if len(listenerCfg.TLS.CipherSuites) != 0 {
			mergedCfg.CipherSuites = listenerCfg.TLS.CipherSuites
		}
	}

	if err := validateListenerTLSConfig(mergedCfg.TLSMinVersion, mergedCfg.CipherSuites); err != nil {
		return nil, err
	}

	return &mergedCfg, nil
}

func resolveListenerSDSConfig(gatewaySDSCfg *structs.GatewayTLSSDSConfig, listenerTLSCfg *structs.GatewayTLSConfig, listenerPort int) (*structs.GatewayTLSSDSConfig, error) {
	var mergedCfg structs.GatewayTLSSDSConfig

	if gatewaySDSCfg != nil {
		mergedCfg.ClusterName = gatewaySDSCfg.ClusterName
		mergedCfg.CertResource = gatewaySDSCfg.CertResource
	}

	if listenerTLSCfg != nil && listenerTLSCfg.SDS != nil {
		if listenerTLSCfg.SDS.ClusterName != "" {
			mergedCfg.ClusterName = listenerTLSCfg.SDS.ClusterName
		}
		if listenerTLSCfg.SDS.CertResource != "" {
			mergedCfg.CertResource = listenerTLSCfg.SDS.CertResource
		}
	}

	// Verify. The merged config must have the two fields empty or the two fields
	// set. The input validation prevents other cases, but this check catches
	// future bugs.
	switch {
	case mergedCfg.ClusterName == "" && mergedCfg.CertResource == "":
		return nil, nil

	case mergedCfg.ClusterName != "" && mergedCfg.CertResource != "":
		return &mergedCfg, nil

	case mergedCfg.ClusterName == "" && mergedCfg.CertResource != "":
		return nil, fmt.Errorf("missing SDS cluster name for listener on port %d", listenerPort)

	case mergedCfg.ClusterName != "" && mergedCfg.CertResource == "":
		return nil, fmt.Errorf("missing SDS cert resource for listener on port %d", listenerPort)
	}

	return &mergedCfg, nil
}

func routeNameForUpstream(l structs.IngressListener, s structs.IngressService) string { //nolint:gocritic // hugeParam: routes.go also calls it with values.
	key := proxycfg.IngressListenerKeyFromListener(l)

	// An upstream service without TLS overrides uses the combined filter chain
	// with all the merged routes.
	if !ingressServiceHasSDSOverrides(s) {
		return key.RouteName()
	}

	// Return a specific route for this service. The service needs a custom filter
	// chain for its custom cert, so its routes also need a separate route. The name
	// must be the same in CE and Enterprise, so that the xDS golden files of the
	// tests agree. So do not use ServiceID.String(): in Enterprise, it includes
	// all the identifiers.
	sn := s.ToServiceName()
	svcIdentifier := sn.Name
	if !sn.InDefaultPartition() || !sn.InDefaultNamespace() {
		// Non-default partition/namespace, use a full identifier
		svcIdentifier = sn.String()
	}
	return fmt.Sprintf("%s_%s", key.RouteName(), svcIdentifier)
}

func ingressServiceHasSDSOverrides(s structs.IngressService) bool { //nolint:gocritic // hugeParam: the callers have values from a range.
	return s.TLS != nil &&
		s.TLS.SDS != nil &&
		s.TLS.SDS.CertResource != ""
}

// makeSDSOverrideFilterChains makes the extra filter chains of an ingress
// listener. Each ingress service with a custom TLS cert from an SDS override
// gets its own filter chain and routes. The result can be empty. The default
// chain and route serve all the other services, which share the default TLS
// config.
func makeSDSOverrideFilterChains(cfgSnap *proxycfg.ConfigSnapshot,
	listenerKey proxycfg.IngressListenerKey,
	sharedOpts *listenerFilterOpts,
) ([]*envoy_listener_v3.FilterChain, error) {
	// makeSDSOverrideFilterChain changes a copy of the options for each
	// service. It does not change the options of the caller.
	filterOpts := *sharedOpts

	listenerCfg, ok := cfgSnap.IngressGateway.Listeners[listenerKey]
	if !ok {
		return nil, fmt.Errorf("no listener config found for listener on port %d", listenerKey.Port)
	}

	var chains []*envoy_listener_v3.FilterChain
	for i := range listenerCfg.Services {
		svc := &listenerCfg.Services[i]
		if !ingressServiceHasSDSOverrides(*svc) {
			continue
		}

		if len(svc.Hosts) < 1 {
			// Shouldn't be possible with validation but be careful
			return nil, fmt.Errorf("no hosts specified with SDS certificate (service %q on listener on port %d)",
				svc.ToServiceName().ToServiceID().String(), listenerKey.Port)
		}

		chain, err := makeSDSOverrideFilterChain(filterOpts, &listenerCfg, svc)
		if err != nil {
			return nil, err
		}
		chains = append(chains, chain)
	}

	return chains, nil
}

// makeSDSOverrideFilterChain makes the filter chain of one service that has a
// certificate resource override. The chain has the TLS cert of the service and
// a filter that loads only the routes of the service. The function changes
// filterOpts, so the caller gives a copy.
func makeSDSOverrideFilterChain(
	filterOpts listenerFilterOpts, //nolint:gocritic // hugeParam: a copy that the function changes.
	listenerCfg *structs.IngressListener,
	svc *structs.IngressService,
) (*envoy_listener_v3.FilterChain, error) {
	routeName := routeNameForUpstream(*listenerCfg, *svc)
	filterOpts.filterName = routeName
	filterOpts.routeName = routeName
	filter, err := makeListenerFilter(&filterOpts)
	if err != nil {
		return nil, err
	}

	commonTLSContext := makeCommonTLSContextFromGatewayServiceTLSConfig(*svc.TLS)
	if commonTLSContext != nil {
		// Configure alpn protocols on TLSContext
		commonTLSContext.AlpnProtocols = getAlpnProtocols(listenerCfg.Protocol)
	}

	tlsContext := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext:         commonTLSContext,
		RequireClientCertificate: &wrapperspb.BoolValue{Value: false},
	}

	transportSocket, err := makeDownstreamTLSTransportSocket(tlsContext)
	if err != nil {
		return nil, err
	}

	return &envoy_listener_v3.FilterChain{
		// Only match traffic for this service's hosts.
		FilterChainMatch: makeSNIFilterChainMatch(svc.Hosts...),
		Filters: []*envoy_listener_v3.Filter{
			filter,
		},
		TransportSocket: transportSocket,
	}, nil
}

func makeTLSParametersFromGatewayTLSConfig(tlsCfg structs.GatewayTLSConfig) *envoy_tls_v3.TlsParameters {
	return makeTLSParametersFromTLSConfig(tlsCfg.TLSMinVersion, tlsCfg.TLSMaxVersion, tlsCfg.CipherSuites)
}

func makeInlineTLSContextFromGatewayTLSConfig(tlsCfg *structs.GatewayTLSConfig, cert *structs.InlineCertificateConfigEntry) *envoy_tls_v3.CommonTlsContext {
	return &envoy_tls_v3.CommonTlsContext{
		TlsParams:       makeTLSParametersFromGatewayTLSConfig(*tlsCfg),
		TlsCertificates: []*envoy_tls_v3.TlsCertificate{makeInlineTLSCertificate(cert)},
	}
}

func makeInlineTLSCertificate(cert *structs.InlineCertificateConfigEntry) *envoy_tls_v3.TlsCertificate {
	return &envoy_tls_v3.TlsCertificate{
		CertificateChain: pemSource(cert.Certificate),
		PrivateKey:       pemSource(cert.PrivateKey),
	}
}

func pemSource(pem string) *envoy_core_v3.DataSource {
	return &envoy_core_v3.DataSource{
		Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: lib.EnsureTrailingNewline(pem)},
	}
}

func makeCommonTLSContextFromGatewayTLSConfig(tlsCfg structs.GatewayTLSConfig) *envoy_tls_v3.CommonTlsContext {
	return &envoy_tls_v3.CommonTlsContext{
		TlsParams:                      makeTLSParametersFromGatewayTLSConfig(tlsCfg),
		TlsCertificateSdsSecretConfigs: makeTLSCertificateSdsSecretConfigsFromSDS(*tlsCfg.SDS),
	}
}

func makeCommonTLSContextFromGatewayServiceTLSConfig(tlsCfg structs.GatewayServiceTLSConfig) *envoy_tls_v3.CommonTlsContext {
	return &envoy_tls_v3.CommonTlsContext{
		TlsParams:                      &envoy_tls_v3.TlsParameters{},
		TlsCertificateSdsSecretConfigs: makeTLSCertificateSdsSecretConfigsFromSDS(*tlsCfg.SDS),
	}
}

func makeTLSCertificateSdsSecretConfigsFromSDS(sdsCfg structs.GatewayTLSSDSConfig) []*envoy_tls_v3.SdsSecretConfig {
	return []*envoy_tls_v3.SdsSecretConfig{
		{
			Name: sdsCfg.CertResource,
			SdsConfig: &envoy_core_v3.ConfigSource{
				ConfigSourceSpecifier: &envoy_core_v3.ConfigSource_ApiConfigSource{
					ApiConfigSource: &envoy_core_v3.ApiConfigSource{
						ApiType:             envoy_core_v3.ApiConfigSource_GRPC,
						TransportApiVersion: envoy_core_v3.ApiVersion_V3,
						// Note: do not set ClusterNames here. They are only for the REST type.
						// This config must be a full gRPC config.
						GrpcServices: []*envoy_core_v3.GrpcService{
							{
								TargetSpecifier: &envoy_core_v3.GrpcService_EnvoyGrpc_{
									EnvoyGrpc: &envoy_core_v3.GrpcService_EnvoyGrpc{
										ClusterName: sdsCfg.ClusterName,
									},
								},
								Timeout: &durationpb.Duration{Seconds: 5},
							},
						},
					},
				},
				ResourceApiVersion: envoy_core_v3.ApiVersion_V3,
			},
		},
	}
}
