// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/types"
)

func (s *ResourceGenerator) makeAPIGatewayListeners(address string, cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message

	for _, ready := range getReadyListeners(cfgSnap) {
		in, err := newAPIGatewayListenerInput(cfgSnap, ready)
		if err != nil {
			return nil, err
		}
		var l *envoy_listener_v3.Listener
		if ready.listenerCfg.Protocol == structs.ListenerProtocolTCP {
			l, err = s.makeAPIGatewayTCPListener(cfgSnap, address, in)
		} else {
			l, err = s.makeAPIGatewaySharedListener(cfgSnap, address, in)
		}
		if err != nil {
			return nil, err
		}
		if l != nil {
			resources = append(resources, l)
		}
	}

	return resources, nil
}

// apiGatewayListenerInput is the TLS data of one ready listener of an API
// gateway.
type apiGatewayListenerInput struct {
	ready *readyListener
	certs []structs.InlineCertificateConfigEntry
	// secretNames has the certificates of a listener that has a
	// file-system-certificate. Then certs is empty.
	secretNames []string
	withTLS     bool
	tlsContext  *envoy_tls_v3.DownstreamTlsContext
	tlsCfg      *structs.GatewayTLSConfig
}

// newAPIGatewayListenerInput collects the certificates and the TLS config of a
// ready listener.
func newAPIGatewayListenerInput(cfgSnap *proxycfg.ConfigSnapshot, ready *readyListener) (*apiGatewayListenerInput, error) {
	var certs []structs.InlineCertificateConfigEntry
	var secretNames []string
	fromStream := hasFileCertificate(ready.boundListenerCfg.Certificates)
	for _, certRef := range ready.boundListenerCfg.Certificates {
		if fromStream {
			if secretCertificate(cfgSnap, &certRef) != nil {
				secretNames = append(secretNames, certificateSecretName(&certRef))
			}
			continue
		}
		cert, ok := cfgSnap.APIGateway.Certificates.Get(certRef)
		if !ok {
			continue
		}
		certs = append(certs, *cert)
	}

	tlsContext, err := makeDownstreamTLSContextFromSnapshotAPIListenerConfig(cfgSnap, &ready.listenerCfg)
	if err != nil {
		return nil, err
	}

	// The filter chains of the inline certificates use the TLS versions
	// and cipher suites of the listener.
	tlsCfg, err := resolveAPIListenerTLSConfig(&ready.listenerCfg.TLS)
	if err != nil {
		return nil, err
	}

	return &apiGatewayListenerInput{
		ready:       ready,
		certs:       certs,
		secretNames: secretNames,
		withTLS:     len(ready.boundListenerCfg.Certificates) > 0,
		tlsContext:  tlsContext,
		tlsCfg:      tlsCfg,
	}, nil
}

// makeAPIGatewayTCPListener makes the listener of a TCP listener of an API
// gateway. It returns no listener and no error when the snapshot has no
// discovery chain for the upstream yet.
func (s *ResourceGenerator) makeAPIGatewayTCPListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	address string,
	in *apiGatewayListenerInput,
) (*envoy_listener_v3.Listener, error) {
	// The upstreams slice always has 1 member or more. The code makes this
	// key and value pair only when the RPC returns a GatewayService.
	u := in.ready.upstreams[0]
	uid := proxycfg.NewUpstreamID(&u)

	chain := cfgSnap.APIGateway.DiscoveryChain[uid]
	if chain == nil {
		// Wait until a chain is present in the snapshot.
		return nil, nil //nolint:nilnil // No listener yet is not an error.
	}

	tcp, err := s.makeGatewayTCPListener(cfgSnap, address, &uid, &u, chain, in.tlsContext)
	if err != nil {
		return nil, err
	}
	l := tcp.listener
	if !in.withTLS {
		return l, nil
	}

	// construct SNI filter chains
	listenerKey := in.ready.listenerKey
	l.FilterChains, err = makeCertificateFilterChains(cfgSnap, in, &listenerFilterOpts{
		useRDS:     tcp.useRDS,
		protocol:   listenerKey.Protocol,
		routeName:  listenerKey.RouteName(),
		cluster:    tcp.clusterName,
		statPrefix: ingressUpstreamStatPrefix,
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		logger:     s.Logger,
	})
	if err != nil {
		return nil, err
	}

	// Add the TLS inspector. It reads the SNI of the connection.
	tlsInspector, err := makeTLSInspectorListenerFilter()
	if err != nil {
		return nil, err
	}
	l.ListenerFilters = []*envoy_listener_v3.ListenerFilter{tlsInspector}
	return l, nil
}

// makeAPIGatewaySharedListener makes the listener of an API gateway port that
// more than one upstream can share.
func (s *ResourceGenerator) makeAPIGatewaySharedListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	address string,
	in *apiGatewayListenerInput,
) (*envoy_listener_v3.Listener, error) {
	listenerKey := in.ready.listenerKey
	listener, filterOpts := s.makeGatewaySharedListener(cfgSnap, address, listenerKey.Protocol, listenerKey.Port, listenerKey.RouteName())

	// Generate any filter chains needed for services with custom TLS certs
	// via SDS.
	sniFilterChains := []*envoy_listener_v3.FilterChain{}
	if in.withTLS {
		chains, err := makeCertificateFilterChains(cfgSnap, in, filterOpts)
		if err != nil {
			return nil, err
		}
		sniFilterChains = chains
	}
	if err := setSNIFilterChains(listener, sniFilterChains); err != nil {
		return nil, err
	}

	// Some services can have no SNI filter chain. If so, add a default
	// filter chain for them.
	if len(sniFilterChains) < len(in.ready.upstreams) && !in.withTLS {
		defaultChain, err := makeDefaultFilterChain(filterOpts, in.tlsContext)
		if err != nil {
			return nil, err
		}
		listener.FilterChains = append(listener.FilterChains, defaultChain)
	}
	return listener, nil
}

// readyListener keeps the parent data of the upstreams of a ready listener.
type readyListener struct {
	listenerKey      proxycfg.APIGatewayListenerKey
	listenerCfg      structs.APIGatewayListener
	boundListenerCfg structs.BoundAPIGatewayListener
	routeReferences  map[structs.ResourceReference]struct{}
	upstreams        []structs.Upstream
}

// getReadyListeners returns a map with the list of upstreams of each ready listener.
func getReadyListeners(cfgSnap *proxycfg.ConfigSnapshot) map[string]*readyListener {
	ready := map[string]*readyListener{}
	for name := range cfgSnap.APIGateway.Listeners {
		l := cfgSnap.APIGateway.Listeners[name]
		// Only include upstreams for listeners that are ready
		if !cfgSnap.APIGateway.GatewayConfig.ListenerIsReady(l.Name) {
			continue
		}

		// For each route bound to the listener
		boundListener := cfgSnap.APIGateway.BoundListeners[l.Name]
		for _, routeRef := range boundListener.Routes {
			// Get all upstreams for the route
			routeUpstreams, ok := cfgSnap.APIGateway.Upstreams[routeRef]
			if !ok {
				continue
			}

			// Filter to upstreams that attach to this specific listener since
			// a route can bind to + have upstreams for multiple listeners
			listenerKey := proxycfg.APIGatewayListenerKeyFromListener(&l)
			routeUpstreamsForListener := routeUpstreams[listenerKey]
			if len(routeUpstreamsForListener) == 0 {
				continue
			}

			// Insert or update readyListener for the listener to include these upstreams
			r, ok := ready[l.Name]
			if !ok {
				r = &readyListener{
					listenerKey:      listenerKey,
					listenerCfg:      l,
					routeReferences:  map[structs.ResourceReference]struct{}{},
					boundListenerCfg: boundListener,
				}
				ready[l.Name] = r
			}
			r.routeReferences[routeRef] = struct{}{}
			r.upstreams = append(r.upstreams, routeUpstreamsForListener...)
		}
	}
	return ready
}

func makeDownstreamTLSContextFromSnapshotAPIListenerConfig(cfgSnap *proxycfg.ConfigSnapshot, listenerCfg *structs.APIGatewayListener) (*envoy_tls_v3.DownstreamTlsContext, error) {
	var downstreamContext *envoy_tls_v3.DownstreamTlsContext

	tlsContext, err := makeCommonTLSContextFromSnapshotAPIGatewayListenerConfig(cfgSnap, listenerCfg)
	if err != nil {
		return nil, err
	}

	if tlsContext != nil {
		// Configure alpn protocols on TLSContext
		tlsContext.AlpnProtocols = getAlpnProtocols(string(listenerCfg.Protocol))

		downstreamContext = &envoy_tls_v3.DownstreamTlsContext{
			CommonTlsContext:         tlsContext,
			RequireClientCertificate: &wrapperspb.BoolValue{Value: false},
		}
	}

	return downstreamContext, nil
}

func makeCommonTLSContextFromSnapshotAPIGatewayListenerConfig(cfgSnap *proxycfg.ConfigSnapshot, listenerCfg *structs.APIGatewayListener) (*envoy_tls_v3.CommonTlsContext, error) {
	var tlsContext *envoy_tls_v3.CommonTlsContext

	// API Gateway TLS config is per listener
	tlsCfg, err := resolveAPIListenerTLSConfig(&listenerCfg.TLS)
	if err != nil {
		return nil, err
	}

	connectTLSEnabled := (!listenerCfg.TLS.IsEmpty())

	if tlsCfg.SDS != nil {
		// Set up listener TLS from SDS
		tlsContext = makeCommonTLSContextFromGatewayTLSConfig(*tlsCfg)
	} else if connectTLSEnabled {
		tlsContext = makeCommonTLSContext(cfgSnap.Leaf(), cfgSnap.RootPEMs(), makeTLSParametersFromGatewayTLSConfig(*tlsCfg))
	}

	return tlsContext, nil
}

func resolveAPIListenerTLSConfig(listenerTLSCfg *structs.APIGatewayTLSConfiguration) (*structs.GatewayTLSConfig, error) {
	var mergedCfg structs.GatewayTLSConfig

	if !listenerTLSCfg.IsEmpty() {
		if listenerTLSCfg.MinVersion != types.TLSVersionUnspecified {
			mergedCfg.TLSMinVersion = listenerTLSCfg.MinVersion
		}
		if listenerTLSCfg.MaxVersion != types.TLSVersionUnspecified {
			mergedCfg.TLSMaxVersion = listenerTLSCfg.MaxVersion
		}
		if len(listenerTLSCfg.CipherSuites) != 0 {
			mergedCfg.CipherSuites = listenerTLSCfg.CipherSuites
		}
	}

	if err := validateListenerTLSConfig(mergedCfg.TLSMinVersion, mergedCfg.CipherSuites); err != nil {
		return nil, err
	}

	return &mergedCfg, nil
}

// makeCertificateFilterChains makes the filter chains of the certificates of a
// listener. The server does not know the hosts of a certificate in files. So the
// certificates from secrets are in one filter chain, and Envoy selects one.
func makeCertificateFilterChains(cfgSnap *proxycfg.ConfigSnapshot, in *apiGatewayListenerInput, filterOpts *listenerFilterOpts) ([]*envoy_listener_v3.FilterChain, error) {
	protocol := in.ready.listenerKey.Protocol
	if len(in.secretNames) == 0 {
		return makeInlineOverrideFilterChains(cfgSnap, in.tlsCfg, protocol, filterOpts, in.certs)
	}
	chain, err := makeInlineFilterChain(*filterOpts, protocol, "default", nil, makeSecretTLSContext(in.tlsCfg, in.secretNames))
	if err != nil {
		return nil, err
	}
	return []*envoy_listener_v3.FilterChain{chain}, nil
}

// makeInlineOverrideFilterChains makes the filter chains of the inline
// certificates of a listener. With more than one certificate, each
// certificate gets a filter chain for its own hosts, and a default chain uses
// the leaf cert from connect.
func makeInlineOverrideFilterChains(cfgSnap *proxycfg.ConfigSnapshot,
	tlsCfg *structs.GatewayTLSConfig,
	protocol string,
	filterOpts *listenerFilterOpts,
	certs []structs.InlineCertificateConfigEntry,
) ([]*envoy_listener_v3.FilterChain, error) {
	var chains []*envoy_listener_v3.FilterChain
	multipleCerts := len(certs) > 1

	overlappingHosts, err := overlappingCertHosts(certs)
	if err != nil {
		return nil, err
	}

	for i := range certs {
		cert := &certs[i]
		var hosts []string

		// With one cert, all ingress traffic uses that cert.
		if multipleCerts {
			// With more certs, each cert gets its own SNI. The default chain uses the
			// gateway certificate that the Consul CA signs.
			hosts, err = uniqueCertHosts(cert, overlappingHosts)
			if err != nil {
				return nil, err
			}
			if len(hosts) == 0 {
				// All the hosts of the cert overlap. Skip the cert. The default filter
				// chain serves its hosts.
				continue
			}
		}

		chain, err := makeInlineFilterChain(*filterOpts, protocol, cert.Name, hosts, makeInlineTLSContextFromGatewayTLSConfig(tlsCfg, cert))
		if err != nil {
			return nil, err
		}
		chains = append(chains, chain)
	}

	if multipleCerts {
		// if we have more than one cert, add a default handler that uses the leaf cert from connect
		chain, err := makeInlineFilterChain(*filterOpts, protocol, "default", nil, makeCommonTLSContext(cfgSnap.Leaf(), cfgSnap.RootPEMs(), makeTLSParametersFromGatewayTLSConfig(*tlsCfg)))
		if err != nil {
			return nil, err
		}
		chains = append(chains, chain)
	}

	return chains, nil
}

// overlappingCertHosts returns the hosts that more than one certificate has.
func overlappingCertHosts(certs []structs.InlineCertificateConfigEntry) (map[string]struct{}, error) {
	allCertHosts := map[string]struct{}{}
	overlappingHosts := map[string]struct{}{}
	// Remove the hosts that overlap only when there are two certificates or
	// more.
	if len(certs) < 2 {
		return overlappingHosts, nil
	}
	for i := range certs {
		hosts, err := certs[i].Hosts()
		if err != nil {
			return nil, fmt.Errorf("unable to parse hosts from x509 certificate: %w", err)
		}
		for _, host := range hosts {
			if _, ok := allCertHosts[host]; ok {
				overlappingHosts[host] = struct{}{}
			}
			allCertHosts[host] = struct{}{}
		}
	}
	return overlappingHosts, nil
}

// uniqueCertHosts returns the hosts of the certificate that no other
// certificate has.
func uniqueCertHosts(cert *structs.InlineCertificateConfigEntry, overlappingHosts map[string]struct{}) ([]string, error) {
	certHosts, err := cert.Hosts()
	if err != nil {
		return nil, fmt.Errorf("unable to parse hosts from x509 certificate: %w", err)
	}
	// Remove the hosts that overlap. So two filter chains do not match the same host.
	var hosts []string
	for _, host := range certHosts {
		if _, ok := overlappingHosts[host]; !ok {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

// makeInlineFilterChain makes the filter chain of one TLS context for the
// hosts. It changes filterOpts, so the caller gives a copy.
func makeInlineFilterChain(
	filterOpts listenerFilterOpts, //nolint:gocritic // hugeParam: a copy that the function changes.
	protocol, name string,
	hosts []string,
	tlsContext *envoy_tls_v3.CommonTlsContext,
) (*envoy_listener_v3.FilterChain, error) {
	filterOpts.filterName = name
	filter, err := makeListenerFilter(&filterOpts)
	if err != nil {
		return nil, err
	}

	// Configure alpn protocols on TLSContext
	tlsContext.AlpnProtocols = getAlpnProtocols(protocol)
	transportSocket, err := makeDownstreamTLSTransportSocket(&envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext:         tlsContext,
		RequireClientCertificate: &wrapperspb.BoolValue{Value: false},
	})
	if err != nil {
		return nil, err
	}

	return &envoy_listener_v3.FilterChain{
		FilterChainMatch: makeSNIFilterChainMatch(hosts...),
		Filters: []*envoy_listener_v3.Filter{
			filter,
		},
		TransportSocket: transportSocket,
	}, nil
}
