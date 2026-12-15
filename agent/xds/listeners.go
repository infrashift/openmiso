// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_grpc_http1_bridge_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/grpc_http1_bridge/v3"
	envoy_grpc_stats_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/grpc_stats/v3"
	envoy_http_router_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	envoy_extensions_filters_listener_http_inspector_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/http_inspector/v3"
	envoy_original_dst_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/original_dst/v3"
	envoy_tls_inspector_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	envoy_connection_limit_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/connection_limit/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_sni_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/sni_cluster/v3"
	envoy_tcp_proxy_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	envoy_type_v3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/xds/accesslogs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
	"github.com/infrashift/openmiso/sdk/iptables"
	"github.com/infrashift/openmiso/types"
)

const virtualIPTag = "virtual"

// listenersFromSnapshot returns the xDS API form of the "listeners" in the snapshot.
func (s *ResourceGenerator) listenersFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		return s.listenersFromSnapshotConnectProxy(cfgSnap)
	case structs.ServiceKindTerminatingGateway,
		structs.ServiceKindMeshGateway,
		structs.ServiceKindIngressGateway,
		structs.ServiceKindAPIGateway:
		return s.listenersFromSnapshotGateway(cfgSnap)
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}

// listenersFromSnapshotConnectProxy returns the "listeners" for a connect
// proxy service.
func (s *ResourceGenerator) listenersFromSnapshotConnectProxy(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	inbound, err := s.makeInboundListener(cfgSnap)
	if err != nil {
		return nil, err
	}
	resources := []proto.Message{inbound}

	in, err := s.newOutboundInput(cfgSnap)
	if err != nil {
		return nil, err
	}
	out, err := s.collectOutbound(in)
	if err != nil {
		return nil, err
	}
	resources = append(resources, out.listeners...)

	outboundListener, err := s.makeTransparentOutboundListener(in, out)
	if err != nil {
		return nil, err
	}
	if outboundListener != nil {
		resources = append(resources, outboundListener)
	}

	queryListeners, err := s.preparedQueryListeners(in)
	if err != nil {
		return nil, err
	}
	resources = append(resources, queryListeners...)

	exposedListeners, err := s.exposedPathListeners(cfgSnap)
	if err != nil {
		return nil, err
	}
	return append(resources, exposedListeners...), nil
}

// collectOutbound returns the outbound listeners and the transparent filter
// chains of the upstreams with a discovery chain, the destinations and the
// upstreams from cluster peers.
func (s *ResourceGenerator) collectOutbound(in *outboundInput) (*outboundResult, error) {
	out := &outboundResult{}
	if err := s.addChainUpstreams(in, out); err != nil {
		return nil, err
	}
	if err := s.addDestinationUpstreams(in, out); err != nil {
		return nil, err
	}
	if err := s.addPeeredUpstreams(in, out); err != nil {
		return nil, err
	}
	return out, nil
}

// outboundInput holds the data that the outbound listeners of a connect
// proxy need.
type outboundInput struct {
	cfgSnap           *proxycfg.ConfigSnapshot
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams
	tracing           *envoy_http_v3.HttpConnectionManager_Tracing
}

// outboundResult collects the outbound listeners of a connect proxy, and the
// filter chains of its transparent outbound listener.
type outboundResult struct {
	listeners         []proto.Message
	filterChains      []*envoy_listener_v3.FilterChain
	needTLSInspector  bool
	needHTTPInspector bool
}

// addTransparentChain adds the filter chain of a transparent upstream. It
// adds the chain only when the chain matches on addresses.
func (out *outboundResult) addTransparentChain(fc *envoy_listener_v3.FilterChain) {
	if fc.FilterChainMatch != nil && len(fc.FilterChainMatch.PrefixRanges) > 0 {
		out.filterChains = append(out.filterChains, fc)
	}
}

// addUserListener adds the listener of the envoy_listener_json escape hatch.
// It returns an error when the JSON is not correct.
func (out *outboundResult) addUserListener(listenerJSON string) error {
	l, err := makeListenerFromUserConfig(listenerJSON)
	if err != nil {
		return err
	}
	out.listeners = append(out.listeners, l)
	return nil
}

// userListenerOrLog returns the listener of the envoy_listener_json escape
// hatch. When the JSON is not correct, it logs the error and returns nil.
func (s *ResourceGenerator) userListenerOrLog(uid *proxycfg.UpstreamID, listenerJSON string) *envoy_listener_v3.Listener {
	l, err := makeListenerFromUserConfig(listenerJSON)
	if err != nil {
		s.Logger.Error("failed to parse envoy_listener_json",
			"upstream", uid,
			"error", err)
		return nil
	}
	return l
}

// newOutboundInput returns the data of the outbound listeners: the upstreams
// snapshot and the tracing config of the proxy.
func (s *ResourceGenerator) newOutboundInput(cfgSnap *proxycfg.ConfigSnapshot) (*outboundInput, error) {
	proxyCfg, err := ParseProxyConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}

	in := &outboundInput{cfgSnap: cfgSnap}
	if proxyCfg.ListenerTracingJSON != "" {
		if in.tracing, err = makeTracingFromUserConfig(proxyCfg.ListenerTracingJSON); err != nil {
			s.Logger.Warn("failed to parse ListenerTracingJSON config", "error", err)
		}
	}

	in.upstreamsSnapshot, err = cfgSnap.ToConfigSnapshotUpstreams()
	if err != nil {
		return nil, err
	}
	return in, nil
}

// makeExplicitUpstreamListener returns the listener of an upstream with a
// local bind port or socket path. The listener has one filter chain.
func (s *ResourceGenerator) makeExplicitUpstreamListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid *proxycfg.UpstreamID,
	upstreamCfg *structs.Upstream,
	balanceType string,
	fc *envoy_listener_v3.FilterChain,
) *envoy_listener_v3.Listener {
	l := makeListener(&makeListenerOpts{
		name:       uid.EnvoyID(),
		accessLogs: cfgSnap.Proxy.AccessLogs,
		direction:  envoy_core_v3.TrafficDirection_OUTBOUND,
		logger:     s.Logger,
		upstream:   upstreamCfg,
	})
	s.injectConnectionBalanceConfig(balanceType, l)
	l.FilterChains = []*envoy_listener_v3.FilterChain{fc}
	return l
}

// addChainUpstreams adds the listeners and the filter chains of the upstreams
// with a discovery chain.
func (s *ResourceGenerator) addChainUpstreams(in *outboundInput, out *outboundResult) error {
	for uid, chain := range in.cfgSnap.ConnectProxy.DiscoveryChain {
		if err := s.addChainUpstream(in, out, &uid, chain); err != nil {
			return err
		}
	}
	return nil
}

// addChainUpstream adds the listener or the transparent filter chain of an
// upstream with a discovery chain.
func (s *ResourceGenerator) addChainUpstream(
	in *outboundInput,
	out *outboundResult,
	uid *proxycfg.UpstreamID,
	chain *structs.CompiledDiscoveryChain,
) error {
	cfgSnap := in.cfgSnap
	upstreamCfg, skip := cfgSnap.ConnectProxy.GetUpstream(uid, &cfgSnap.ProxyID.EnterpriseMeta)
	if skip {
		// The discovery chain has no known explicit or implicit upstream.
		return nil
	}

	cfg := s.getAndModifyUpstreamConfigForListener(uid, upstreamCfg, chain)

	// The escape hatch replaces the listener of the upstream.
	if cfg.EnvoyListenerJSON != "" {
		return out.addUserListener(cfg.EnvoyListenerJSON)
	}

	// Only HTTP services with a customized discovery chain use RDS (the Envoy
	// Route Discovery Service).
	useRDS := chain.Protocol != protocolTCP && !chain.Default

	// Without RDS, the filter chain needs a cluster name. With RDS, the
	// dynamic routes get the cluster names.
	clusterName := ""
	if !useRDS {
		var err error
		if clusterName, err = s.chainClusterName(in, chain); err != nil || clusterName == "" {
			return err
		}
	}

	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs:  &cfgSnap.Proxy.AccessLogs,
		routeName:   uid.EnvoyID(),
		clusterName: clusterName,
		filterName:  fmt.Sprintf("%s.%s.%s.%s", chain.ServiceName, chain.Namespace, chain.Partition, chain.Datacenter),
		protocol:    cfg.Protocol,
		useRDS:      useRDS,
		tracing:     in.tracing,
	})
	if err != nil {
		return err
	}

	// An upstream with a local bind port or socket path gets its own listener.
	if upstreamCfg != nil && upstreamCfg.HasLocalPortOrSocket() {
		out.listeners = append(out.listeners,
			s.makeExplicitUpstreamListener(cfgSnap, uid, upstreamCfg, cfg.BalanceOutboundConnections, filterChain))
		return nil
	}

	// A transparent proxy has one outbound listener, with a filter chain for
	// each upstream.
	filterChain.FilterChainMatch = makeFilterChainMatchFromAddrs(s.chainVirtualIPs(cfgSnap, uid, chain))
	out.addTransparentChain(filterChain)
	return nil
}

// chainClusterName returns the cluster name of the only target of a discovery
// chain. It returns an empty name when the cluster is not ready.
func (s *ResourceGenerator) chainClusterName(in *outboundInput, chain *structs.CompiledDiscoveryChain) (string, error) {
	target, err := simpleChainTarget(chain)
	if err != nil {
		return "", err
	}
	return s.getTargetClusterName(in.upstreamsSnapshot, chain, target.ID, false), nil
}

// chainVirtualIPs returns the virtual IPs of the upstream of a discovery
// chain. The transparent proxy matches the traffic on these addresses. It does
// not match on all the endpoints. If it did, a dial to an instance address
// could go to any of the instances.
func (s *ResourceGenerator) chainVirtualIPs(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid *proxycfg.UpstreamID,
	chain *structs.CompiledDiscoveryChain,
) map[string]struct{} {
	uniqueAddrs := make(map[string]struct{})
	if chain.Partition == cfgSnap.ProxyID.PartitionOrDefault() {
		for _, ip := range chain.AutoVirtualIPs {
			uniqueAddrs[ip] = struct{}{}
		}
		for _, ip := range chain.ManualVirtualIPs {
			uniqueAddrs[ip] = struct{}{}
		}
	}

	endpoints := cfgSnap.ConnectProxy.WatchedUpstreamEndpoints[*uid][chain.ID()]
	for i := range endpoints {
		e := &endpoints[i]
		if e.Service.Kind == structs.ServiceKind(structs.TerminatingGateway) {
			key := structs.ServiceGatewayVirtualIPTag(chain.CompoundServiceName())
			if vip := e.Service.TaggedAddresses[key]; vip.Address != "" {
				uniqueAddrs[vip.Address] = struct{}{}
			}
			continue
		}
		addEndpointVirtualIPs(uniqueAddrs, e, cfgSnap.ProxyID.PartitionOrDefault())
	}
	s.logManyVirtualIPs(uid, uniqueAddrs)
	return uniqueAddrs
}

// addEndpointVirtualIPs adds the virtual IPs of an endpoint to uniqueAddrs.
func addEndpointVirtualIPs(uniqueAddrs map[string]struct{}, e *structs.CheckServiceNode, proxyPartition string) {
	if vip := e.Service.TaggedAddresses[structs.TaggedAddressVirtualIP]; vip.Address != "" {
		uniqueAddrs[vip.Address] = struct{}{}
	}

	// consul-k8s keeps the ClusterIP of a service in the virtualIPTag. Match
	// on it only when the upstream is in the partition of the proxy: the IP
	// is not always unique across k8s clusters. For a service from a peer,
	// the partitions are always equal.
	if acl.EqualPartitions(e.Node.PartitionOrDefault(), proxyPartition) {
		if vip := e.Service.TaggedAddresses[virtualIPTag]; vip.Address != "" {
			uniqueAddrs[vip.Address] = struct{}{}
		}
	}
}

// logManyVirtualIPs logs a debug message when an upstream has more than two
// virtual IPs.
func (s *ResourceGenerator) logManyVirtualIPs(uid *proxycfg.UpstreamID, uniqueAddrs map[string]struct{}) {
	if len(uniqueAddrs) > 2 {
		s.Logger.Debug("detected multiple virtual IPs for an upstream, all will be used to match traffic",
			"upstream", uid, "ip_count", len(uniqueAddrs))
	}
}

// addDestinationUpstreams adds the filter chains of the destinations of the
// upstreams to the transparent outbound listener.
func (s *ResourceGenerator) addDestinationUpstreams(in *outboundInput, out *outboundResult) error {
	configuredPorts := make(map[int]struct{})
	return in.cfgSnap.ConnectProxy.DestinationsUpstream.ForEachKeyE(func(uid proxycfg.UpstreamID) error {
		svcConfig, ok := in.cfgSnap.ConnectProxy.DestinationsUpstream.Get(uid)
		if !ok || svcConfig == nil {
			return nil
		}

		if !structs.IsProtocolHTTPLike(svcConfig.Protocol) {
			return s.addTCPDestination(in, out, &uid, svcConfig)
		}
		// All the HTTP destinations on a port share one filter chain.
		if _, ok := configuredPorts[svcConfig.Destination.Port]; ok {
			return nil
		}
		configuredPorts[svcConfig.Destination.Port] = struct{}{}
		return s.addHTTPDestination(in, out, svcConfig)
	})
}

// addHTTPDestination adds the shared RDS filter chain of the HTTP
// destinations on the port of svcConfig.
func (s *ResourceGenerator) addHTTPDestination(in *outboundInput, out *outboundResult, svcConfig *structs.ServiceConfigEntry) error {
	const name = "~http" // the name of the shared route
	routeName := clusterNameForDestination(in.cfgSnap, name, strconv.Itoa(svcConfig.Destination.Port), svcConfig.NamespaceOrDefault(), svcConfig.PartitionOrDefault())
	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs: &in.cfgSnap.Proxy.AccessLogs,
		routeName:  routeName,
		filterName: routeName,
		protocol:   svcConfig.Protocol,
		useRDS:     true,
		tracing:    in.tracing,
	})
	if err != nil {
		return err
	}
	filterChain.FilterChainMatch = makeFilterChainMatchFromAddressWithPort("", svcConfig.Destination.Port)
	out.filterChains = append(out.filterChains, filterChain)
	out.needHTTPInspector = true
	return nil
}

// addTCPDestination adds a filter chain for each address of a TCP
// destination.
func (s *ResourceGenerator) addTCPDestination(
	in *outboundInput,
	out *outboundResult,
	uid *proxycfg.UpstreamID,
	svcConfig *structs.ServiceConfigEntry,
) error {
	for _, address := range svcConfig.Destination.Addresses {
		clusterName := clusterNameForDestination(in.cfgSnap, uid.Name, address, uid.NamespaceOrDefault(), uid.PartitionOrDefault())

		filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
			accessLogs:  &in.cfgSnap.Proxy.AccessLogs,
			routeName:   uid.EnvoyID(),
			clusterName: clusterName,
			filterName:  clusterName,
			protocol:    svcConfig.Protocol,
			tracing:     in.tracing,
		})
		if err != nil {
			return err
		}

		filterChain.FilterChainMatch = makeFilterChainMatchFromAddressWithPort(address, svcConfig.Destination.Port)
		out.filterChains = append(out.filterChains, filterChain)
		out.needTLSInspector = out.needTLSInspector || len(filterChain.FilterChainMatch.ServerNames) != 0
	}
	return nil
}

// addPeeredUpstreams adds the listeners and the filter chains of the explicit
// and implicit upstreams from cluster peers. These upstreams have no
// discovery chains.
func (s *ResourceGenerator) addPeeredUpstreams(in *outboundInput, out *outboundResult) error {
	for _, uid := range in.cfgSnap.ConnectProxy.PeeredUpstreamIDs() {
		if err := s.addPeeredUpstream(in, out, &uid); err != nil {
			return err
		}
	}
	return nil
}

// addPeeredUpstream adds the listener or the transparent filter chain of an
// upstream from a cluster peer.
func (s *ResourceGenerator) addPeeredUpstream(in *outboundInput, out *outboundResult, uid *proxycfg.UpstreamID) error {
	cfgSnap := in.cfgSnap
	upstreamCfg, skip := cfgSnap.ConnectProxy.GetUpstream(uid, &cfgSnap.ProxyID.EnterpriseMeta)
	if skip { // The upstream is not a known explicit or implicit upstream.
		return nil
	}

	peerMeta, found := cfgSnap.ConnectProxy.UpstreamPeerMeta(uid)
	if !found {
		s.Logger.Warn("failed to fetch upstream peering metadata for listener", "uid", uid)
	}
	cfg := s.getAndModifyUpstreamConfigForPeeredListener(uid, upstreamCfg, peerMeta)

	// The escape hatch replaces the listener of the upstream.
	if cfg.EnvoyListenerJSON != "" {
		if l := s.userListenerOrLog(uid, cfg.EnvoyListenerJSON); l != nil {
			out.listeners = append(out.listeners, l)
		}
		return nil
	}

	tbs, ok := cfgSnap.ConnectProxy.UpstreamPeerTrustBundles.Get(uid.Peer)
	if !ok {
		// This cannot occur: each upstream in the loop has a trust bundle.
		return fmt.Errorf("trust bundle not ready for peer %s", uid.Peer)
	}
	clusterName := generatePeeredClusterName(uid, tbs)

	// An upstream with a local bind port or socket path gets its own listener.
	if upstreamCfg != nil && upstreamCfg.HasLocalPortOrSocket() {
		l, err := s.makePeeredExplicitListener(cfgSnap, uid, upstreamCfg, &cfg, clusterName)
		if err != nil {
			return err
		}
		out.listeners = append(out.listeners, l)
		return nil
	}

	// A transparent proxy has one outbound listener, with a filter chain for
	// each upstream.
	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs:  &cfgSnap.Proxy.AccessLogs,
		routeName:   uid.EnvoyID(),
		clusterName: clusterName,
		filterName: fmt.Sprintf("%s.%s.%s",
			uid.Name,
			uid.NamespaceOrDefault(),
			uid.Peer),
		protocol:   cfg.Protocol,
		useRDS:     false,
		statPrefix: "upstream_peered.",
		tracing:    in.tracing,
	})
	if err != nil {
		return err
	}
	filterChain.FilterChainMatch = makeFilterChainMatchFromAddrs(s.peerVirtualIPs(cfgSnap, uid))
	out.addTransparentChain(filterChain)
	return nil
}

// makePeeredExplicitListener returns the listener of an upstream from a
// cluster peer with a local bind port or socket path.
func (s *ResourceGenerator) makePeeredExplicitListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid *proxycfg.UpstreamID,
	upstreamCfg *structs.Upstream,
	cfg *structs.UpstreamConfig,
	clusterName string,
) (*envoy_listener_v3.Listener, error) {
	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs:  &cfgSnap.Proxy.AccessLogs,
		clusterName: clusterName,
		filterName: fmt.Sprintf("%s.%s.%s",
			upstreamCfg.DestinationName,
			upstreamCfg.DestinationNamespace,
			upstreamCfg.DestinationPeer),
		routeName:  uid.EnvoyID(),
		protocol:   cfg.Protocol,
		useRDS:     false,
		statPrefix: "upstream_peered.",
	})
	if err != nil {
		return nil, err
	}
	return s.makeExplicitUpstreamListener(cfgSnap, uid, upstreamCfg, cfg.BalanceOutboundConnections, filterChain), nil
}

// peerVirtualIPs returns the virtual IPs of an upstream from a cluster peer.
// The transparent proxy matches the traffic on these addresses.
func (s *ResourceGenerator) peerVirtualIPs(cfgSnap *proxycfg.ConfigSnapshot, uid *proxycfg.UpstreamID) map[string]struct{} {
	uniqueAddrs := make(map[string]struct{})
	endpoints, ok := cfgSnap.ConnectProxy.PeerUpstreamEndpoints.Get(*uid)
	if !ok {
		return uniqueAddrs
	}
	for i := range endpoints {
		addEndpointVirtualIPs(uniqueAddrs, &endpoints[i], cfgSnap.ProxyID.PartitionOrDefault())
	}
	s.logManyVirtualIPs(uid, uniqueAddrs)
	return uniqueAddrs
}

// makeTransparentOutboundListener returns the outbound listener of a
// transparent proxy, with the filter chains of out. It returns nil when the
// proxy is not transparent, and when the listener has no filter chain.
func (s *ResourceGenerator) makeTransparentOutboundListener(in *outboundInput, out *outboundResult) (*envoy_listener_v3.Listener, error) {
	cfgSnap := in.cfgSnap
	if cfgSnap.Proxy.Mode != structs.ProxyModeTransparent {
		return nil, nil
	}

	l, err := s.makeTransparentListenerShell(cfgSnap, out)
	if err != nil {
		return nil, err
	}

	// Add a passthrough for each mesh endpoint that a client can dial
	// directly, without a virtual IP.
	passthroughChains, err := s.makePassthroughFilterChains(cfgSnap)
	if err != nil {
		return nil, err
	}
	out.filterChains = append(out.filterChains, passthroughChains...)
	sortFilterChains(out.filterChains)
	l.FilterChains = out.filterChains

	// Add a catch-all filter chain. It is a TCP proxy to destinations outside
	// the mesh.
	if meshConf := cfgSnap.MeshConfig(); meshConf == nil ||
		!meshConf.TransparentProxy.MeshDestinationsOnly {
		filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
			accessLogs:  &cfgSnap.Proxy.AccessLogs,
			clusterName: OriginalDestinationClusterName,
			filterName:  OriginalDestinationClusterName,
			protocol:    protocolTCP,
		})
		if err != nil {
			return nil, err
		}
		l.DefaultFilterChain = filterChain
	}

	// Add the outbound listener only when it has a filter chain.
	if len(l.FilterChains) == 0 && l.DefaultFilterChain == nil {
		return nil, nil
	}
	return l, nil
}

// makeTransparentListenerShell returns the outbound listener of a transparent
// proxy with its listener filters, but without filter chains.
func (s *ResourceGenerator) makeTransparentListenerShell(cfgSnap *proxycfg.ConfigSnapshot, out *outboundResult) (*envoy_listener_v3.Listener, error) {
	port := iptables.DefaultTProxyOutboundPort
	if cfgSnap.Proxy.TransparentProxy.OutboundListenerPort != 0 {
		port = cfgSnap.Proxy.TransparentProxy.OutboundListenerPort
	}

	// The original_dst listener filter gets the original destination address
	// from before the iptables redirect. A transparent proxy needs it: its
	// filter chains match on the destination IP address. Without the filter,
	// no chain matches.
	originalDstFilter, err := makeEnvoyListenerFilter("envoy.filters.listener.original_dst", &envoy_original_dst_v3.OriginalDst{})
	if err != nil {
		return nil, err
	}

	l := makeListener(&makeListenerOpts{
		name:       xdscommon.OutboundListenerName,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       localhostIPv4,
		port:       port,
		direction:  envoy_core_v3.TrafficDirection_OUTBOUND,
		logger:     s.Logger,
	})
	l.ListenerFilters = []*envoy_listener_v3.ListenerFilter{originalDstFilter}

	if out.needTLSInspector {
		tlsInspector, err := makeTLSInspectorListenerFilter()
		if err != nil {
			return nil, err
		}
		l.ListenerFilters = append(l.ListenerFilters, tlsInspector)
	}

	if out.needHTTPInspector {
		httpInspector, err := makeHTTPInspectorListenerFilter()
		if err != nil {
			return nil, err
		}
		l.ListenerFilters = append(l.ListenerFilters, httpInspector)
	}
	return l, nil
}

// makePassthroughFilterChains returns a passthrough filter chain for each
// target with addresses that a client can dial directly.
func (s *ResourceGenerator) makePassthroughFilterChains(cfgSnap *proxycfg.ConfigSnapshot) ([]*envoy_listener_v3.FilterChain, error) {
	var passthroughChains []*envoy_listener_v3.FilterChain
	for _, targets := range cfgSnap.ConnectProxy.PassthroughUpstreams {
		for tid, addrs := range targets {
			uid := proxycfg.NewUpstreamIDFromTargetID(tid)

			sni := connect.ServiceSNI(
				uid.Name, "", uid.NamespaceOrDefault(), uid.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)

			filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
				accessLogs:  &cfgSnap.Proxy.AccessLogs,
				clusterName: "passthrough~" + sni,
				filterName:  fmt.Sprintf("%s.%s.%s.%s", uid.Name, uid.NamespaceOrDefault(), uid.PartitionOrDefault(), cfgSnap.Datacenter),
				protocol:    protocolTCP,
			})
			if err != nil {
				return nil, err
			}
			filterChain.FilterChainMatch = makeFilterChainMatchFromAddrs(addrs)
			passthroughChains = append(passthroughChains, filterChain)
		}
	}
	return passthroughChains, nil
}

// sortFilterChains sorts the filter chains with a stable sort. Then a list in
// a different order does not cause a drain.
func sortFilterChains(chains []*envoy_listener_v3.FilterChain) {
	sort.SliceStable(chains, func(i, j int) bool {
		return filterChainSortKey(chains[i]) < filterChainSortKey(chains[j])
	})
}

// filterChainSortKey returns the sort key of a filter chain: its first prefix
// range, its first server name and its destination port.
func filterChainSortKey(fc *envoy_listener_v3.FilterChain) string {
	m := fc.GetFilterChainMatch()
	key := ""
	if len(m.GetPrefixRanges()) > 0 {
		key += m.GetPrefixRanges()[0].GetAddressPrefix() +
			"/" + m.GetPrefixRanges()[0].GetPrefixLen().String() +
			":" + m.GetDestinationPort().String()
	}
	if len(m.GetServerNames()) > 0 {
		key += m.GetServerNames()[0] + ":" + m.GetDestinationPort().String()
	} else {
		key += m.GetDestinationPort().String()
	}
	return key
}

// preparedQueryListeners returns the listeners of the prepared query
// upstreams. These explicit upstreams have no discovery chains.
func (s *ResourceGenerator) preparedQueryListeners(in *outboundInput) ([]proto.Message, error) {
	cfgSnap := in.cfgSnap
	var listeners []proto.Message
	for uid, u := range cfgSnap.ConnectProxy.UpstreamConfig {
		if u.DestinationType != structs.UpstreamDestTypePreparedQuery {
			continue
		}

		cfg, err := structs.ParseUpstreamConfig(u.Config)
		if err != nil {
			// Do not fail on a config error. Log a warning. On an error, the
			// parse function returns the default config, so it is safe to
			// continue.
			s.Logger.Warn("failed to parse", "upstream", uid, "error", err)
		}

		// The escape hatch replaces the listener of the upstream.
		if cfg.EnvoyListenerJSON != "" {
			if l := s.userListenerOrLog(&uid, cfg.EnvoyListenerJSON); l != nil {
				listeners = append(listeners, l)
			}
			continue
		}

		filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
			// TODO (SNI partition) add partition for upstream SNI
			accessLogs:  &cfgSnap.Proxy.AccessLogs,
			clusterName: connect.UpstreamSNI(u, "", cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain),
			filterName:  uid.EnvoyID(),
			routeName:   uid.EnvoyID(),
			protocol:    cfg.Protocol,
			tracing:     in.tracing,
		})
		if err != nil {
			return nil, err
		}
		listeners = append(listeners,
			s.makeExplicitUpstreamListener(cfgSnap, &uid, u, cfg.BalanceOutboundConnections, filterChain))
	}
	return listeners, nil
}

// exposedPathListeners returns a listener for each exposed path. When
// Expose.Checks is true, the paths include the paths of the health checks.
func (s *ResourceGenerator) exposedPathListeners(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	cfgSnap.Proxy.Expose.Finalize()
	// Use a copy, so that the append does not write into the snapshot.
	paths := slices.Clone(cfgSnap.Proxy.Expose.Paths)
	if cfgSnap.Proxy.Expose.Checks {
		paths = append(paths, s.exposeCheckPaths(cfgSnap, "listener")...)
	}

	listeners := make([]proto.Message, 0, len(paths))
	for i := range paths {
		path := &paths[i]
		clusterName := xdscommon.LocalAppClusterName
		if path.LocalPathPort != cfgSnap.Proxy.LocalServicePort {
			clusterName = makeExposeClusterName(path.LocalPathPort)
		}

		l, err := s.makeExposedCheckListener(cfgSnap, clusterName, path)
		if err != nil {
			return nil, err
		}
		listeners = append(listeners, l)
	}
	return listeners, nil
}

func makeFilterChainMatchFromAddrs(addrs map[string]struct{}) *envoy_listener_v3.FilterChainMatch {
	ranges := make([]*envoy_core_v3.CidrRange, 0)

	for addr := range addrs {
		ip := net.ParseIP(addr)
		if ip == nil {
			continue
		}

		pfxLen := uint32(32)
		if ip.To4() == nil {
			pfxLen = 128
		}
		ranges = append(ranges, &envoy_core_v3.CidrRange{
			AddressPrefix: addr,
			PrefixLen:     &wrapperspb.UInt32Value{Value: pfxLen},
		})
	}

	// A stable sort of the match rules stops a drain of the listener when the
	// list order changes.
	sort.SliceStable(ranges, func(i, j int) bool {
		return ranges[i].AddressPrefix < ranges[j].AddressPrefix
	})

	return &envoy_listener_v3.FilterChainMatch{
		PrefixRanges: ranges,
	}
}

func makeFilterChainMatchFromAddressWithPort(address string, port int) *envoy_listener_v3.FilterChainMatch {
	ip := net.ParseIP(address)
	if ip == nil {
		if address != "" {
			return &envoy_listener_v3.FilterChainMatch{
				ServerNames:     []string{address},
				DestinationPort: makeUint32Value(port),
			}
		}
		return &envoy_listener_v3.FilterChainMatch{
			DestinationPort: makeUint32Value(port),
		}
	}

	pfxLen := 32
	if ip.To4() == nil {
		pfxLen = 128
	}
	return &envoy_listener_v3.FilterChainMatch{
		PrefixRanges: []*envoy_core_v3.CidrRange{{
			AddressPrefix: address,
			PrefixLen:     makeUint32Value(pfxLen),
		}},
		DestinationPort: makeUint32Value(port),
	}
}

// parseCheckPath returns the exposed path of an HTTP or gRPC health check.
// When the check has both, the gRPC values win.
func parseCheckPath(check *structs.CheckType) (structs.ExposePath, error) {
	path := structs.ExposePath{}
	if check.HTTP != "" {
		if err := parseHTTPCheckPath(check, &path); err != nil {
			return path, err
		}
	}
	if check.GRPC != "" {
		if err := parseGRPCCheckPath(check, &path); err != nil {
			return path, err
		}
	}
	path.ParsedFromCheck = true
	return path, nil
}

// parseHTTPCheckPath sets the path and the ports of an HTTP health check.
// The local port comes from the HTTP target, and the listener port comes from
// the proxied HTTP target.
func parseHTTPCheckPath(check *structs.CheckType, path *structs.ExposePath) error {
	path.Protocol = protocolHTTP

	u, err := url.Parse(check.HTTP)
	if err != nil {
		return fmt.Errorf("failed to parse url %q: %w", check.HTTP, err)
	}
	path.Path = u.Path
	if path.LocalPathPort, err = portFromHost(u.Host, check.HTTP); err != nil {
		return err
	}

	u, err = url.Parse(check.ProxyHTTP)
	if err != nil {
		return fmt.Errorf("failed to parse url %q: %w", check.ProxyHTTP, err)
	}
	path.ListenerPort, err = portFromHost(u.Host, check.ProxyHTTP)
	return err
}

// parseGRPCCheckPath sets the path and the ports of a gRPC health check. The
// targets have the form host/service. The local port comes from the gRPC
// target, and the listener port comes from the proxied gRPC target.
func parseGRPCCheckPath(check *structs.CheckType, path *structs.ExposePath) error {
	path.Path = "/grpc.health.v1.Health/Check"
	path.Protocol = protocolHTTP2

	var err error
	if path.LocalPathPort, err = portFromHost(strings.SplitN(check.GRPC, "/", 2)[0], check.GRPC); err != nil {
		return err
	}
	path.ListenerPort, err = portFromHost(strings.SplitN(check.ProxyGRPC, "/", 2)[0], check.ProxyGRPC)
	return err
}

// portFromHost returns the port of a host:port value. The source is the
// value for the error text.
func portFromHost(host, source string) (int, error) {
	_, portStr, err := net.SplitHostPort(host)
	if err != nil {
		return 0, fmt.Errorf("failed to parse port from %q: %w", source, err)
	}
	port, err := parsePort(portStr)
	if err != nil {
		return 0, fmt.Errorf("failed to parse port from %q: %w", source, err)
	}
	return port, nil
}

// listenersFromSnapshotGateway returns the listeners of a terminating, mesh,
// ingress or API gateway.
func (s *ResourceGenerator) listenersFromSnapshotGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	cfg, err := ParseGatewayConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}

	var resources []proto.Message
	for _, a := range gatewayBindAddresses(cfgSnap, &cfg) {
		listeners, err := s.makeGatewayListeners(cfgSnap, a)
		if err != nil {
			return nil, err
		}
		resources = append(resources, listeners...)
	}
	// A config parse error gives only the warning above.
	return resources, nil
}

// gatewayNamedAddress is a bind address of a gateway, with its name.
type gatewayNamedAddress struct {
	name string
	structs.ServiceAddress
}

// gatewayBindAddresses returns the unique bind addresses of a gateway, in the
// order of their names. Two listeners cannot bind to the same address and
// port, also with the any addresses. When two names have the same address,
// the first name wins, so that the result is stable.
func gatewayBindAddresses(cfgSnap *proxycfg.ConfigSnapshot, cfg *GatewayConfig) []gatewayNamedAddress {
	addrs := make([]gatewayNamedAddress, 0, 1+len(cfgSnap.TaggedAddresses)+len(cfg.BindAddresses))
	if !cfg.NoDefaultBind {
		addr := cfgSnap.Address
		if addr == "" {
			addr = "0.0.0.0"
		}
		addrs = append(addrs, gatewayNamedAddress{
			name:           "default",
			ServiceAddress: structs.ServiceAddress{Address: addr, Port: cfgSnap.Port},
		})
	}

	if cfg.BindTaggedAddresses {
		for name, addrCfg := range cfgSnap.TaggedAddresses {
			addrs = append(addrs, gatewayNamedAddress{
				name:           name,
				ServiceAddress: structs.ServiceAddress{Address: addrCfg.Address, Port: addrCfg.Port},
			})
		}
	}

	for name, addrCfg := range cfg.BindAddresses {
		addrs = append(addrs, gatewayNamedAddress{
			name:           name,
			ServiceAddress: structs.ServiceAddress{Address: addrCfg.Address, Port: addrCfg.Port},
		})
	}

	sort.Slice(addrs, func(i, j int) bool {
		return addrs[i].name < addrs[j].name
	})

	seen := make(map[structs.ServiceAddress]bool, len(addrs))
	unique := addrs[:0]
	for _, a := range addrs {
		if seen[a.ServiceAddress] {
			continue
		}
		seen[a.ServiceAddress] = true
		unique = append(unique, a)
	}
	return unique
}

// makeGatewayListeners returns the listeners of a gateway on a bind address.
func (s *ResourceGenerator) makeGatewayListeners(cfgSnap *proxycfg.ConfigSnapshot, a gatewayNamedAddress) ([]proto.Message, error) {
	switch cfgSnap.Kind {
	case structs.ServiceKindTerminatingGateway:
		return oneListener(s.makeTerminatingGatewayListener(cfgSnap, a.name, a.Address, a.Port))
	case structs.ServiceKindAPIGateway:
		return s.makeAPIGatewayListeners(a.Address, cfgSnap)
	case structs.ServiceKindIngressGateway:
		return s.makeIngressGatewayListeners(a.Address, cfgSnap)
	case structs.ServiceKindMeshGateway:
		return oneListener(s.makeMeshGatewayListener(a.name, a.Address, a.Port, cfgSnap))
	default:
		return nil, nil
	}
}

// oneListener returns a list with the listener. It returns an empty list when
// the listener is nil, and the error when err is not nil.
func oneListener(l *envoy_listener_v3.Listener, err error) ([]proto.Message, error) {
	if err != nil || l == nil {
		return nil, err
	}
	return []proto.Message{l}, nil
}

// makeListenerOpts holds the name and the bind data of a listener. The
// caller must add the filters to the listener.
//
// A note on names: when the config of an Envoy listener changes, Envoy tries
// to move the connections gracefully. So Envoy cannot change the bind
// address or port of a listener that runs. A user can change the bind address
// or port of the public or upstream listeners. So the unique name of the
// listener includes them. When the user changes them, Envoy makes a new
// listener on the new address and port. Envoy closes the old listener when it
// is not in the config.
type makeListenerOpts struct {
	addr       string
	accessLogs structs.AccessLogsConfig
	logger     *slog.Logger
	mode       string
	name       string
	path       string
	port       int
	direction  envoy_core_v3.TrafficDirection
	upstream   *structs.Upstream
}

func makeListener(in *makeListenerOpts) *envoy_listener_v3.Listener {
	opts := *in // The function changes its copy.
	if opts.upstream != nil && opts.upstream.LocalBindPort == 0 && opts.upstream.LocalBindSocketPath != "" {
		opts.path = opts.upstream.LocalBindSocketPath
		opts.mode = opts.upstream.LocalBindSocketMode
		return makePipeListener(&opts)
	}
	if opts.upstream != nil {
		opts.port = opts.upstream.LocalBindPort
		opts.addr = opts.upstream.LocalBindAddress
		return makeListenerWithDefault(&opts)
	}

	return makeListenerWithDefault(&opts)
}

func makeListenerWithDefault(opts *makeListenerOpts) *envoy_listener_v3.Listener {
	addr := opts.addr
	if addr == "" {
		addr = localhostIPv4
	}
	accessLog, err := accesslogs.MakeAccessLogs(&opts.accessLogs, true)
	if err != nil && opts.logger != nil {
		// Since access logging is non-essential for routing, warn and move on
		opts.logger.Warn("error generating access log xds", "error", err)
	}
	return &envoy_listener_v3.Listener{
		Name:             fmt.Sprintf("%s:%s:%d", opts.name, addr, opts.port),
		AccessLog:        accessLog,
		Address:          makeAddress(addr, opts.port),
		TrafficDirection: opts.direction,
	}
}

func makePipeListener(opts *makeListenerOpts) *envoy_listener_v3.Listener {
	// The config checks already verified the mode, so the parse does not fail.
	modeInt, err := strconv.ParseUint(opts.mode, 0, 32)
	if err != nil {
		modeInt = 0
	}
	accessLog, err := accesslogs.MakeAccessLogs(&opts.accessLogs, true)
	if err != nil && opts.logger != nil {
		// Since access logging is non-essential for routing, warn and move on
		opts.logger.Warn("error generating access log xds", "error", err)
	}
	return &envoy_listener_v3.Listener{
		Name:             fmt.Sprintf("%s:%s", opts.name, opts.path),
		AccessLog:        accessLog,
		Address:          makePipeAddress(opts.path, uint32(modeInt)),
		TrafficDirection: opts.direction,
	}
}

// makeListenerFromUserConfig returns the listener config that a JSON string
// gives, or an error when the string is not correct.
//
// The config is a JSON string in canonical proto3 form. Config that other
// systems make is likely in this form.
func makeListenerFromUserConfig(configJSON string) (*envoy_listener_v3.Listener, error) {
	var l envoy_listener_v3.Listener
	if err := unmarshalUserConfig(configJSON, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

// unmarshalUserConfig decodes a user config into msg. The config is a JSON
// anypb.Any with a type field.
func unmarshalUserConfig(configJSON string, msg proto.Message) error {
	var typed anypb.Any
	if err := protojson.Unmarshal([]byte(configJSON), &typed); err != nil {
		return err
	}
	return proto.Unmarshal(typed.Value, msg)
}

func (s *ResourceGenerator) injectConnectionBalanceConfig(balanceType string, listener *envoy_listener_v3.Listener) {
	switch balanceType {
	case "":
		// By default, the listener has no balance config.
	case structs.ConnectionExactBalance:
		listener.ConnectionBalanceConfig = &envoy_listener_v3.Listener_ConnectionBalanceConfig{
			BalanceType: &envoy_listener_v3.Listener_ConnectionBalanceConfig_ExactBalance_{},
		}
	default:
		s.Logger.Warn("ignoring invalid connection balance option", "value", balanceType)
	}
}

// injectConnectFilters makes the authz filter the first filter in each filter
// chain of a public listener. This stops unauthorized access.
func (s *ResourceGenerator) injectConnectFilters(cfgSnap *proxycfg.ConfigSnapshot, listener *envoy_listener_v3.Listener) error {
	authzFilter, err := makeRBACNetworkFilter(
		cfgSnap.ConnectProxy.Intentions,
		cfgSnap.IntentionDefaultAllow,
		localRBACInfo(cfgSnap),
		cfgSnap.ConnectProxy.InboundPeerTrustBundles,
	)
	if err != nil {
		return err
	}

	for idx := range listener.FilterChains {
		// Insert our authz filter before any others
		listener.FilterChains[idx].Filters = append([]*envoy_listener_v3.Filter{
			authzFilter,
		}, listener.FilterChains[idx].Filters...)
	}
	return nil
}

const (
	httpConnectionManagerOldName = "envoy.http_connection_manager"
	httpConnectionManagerNewName = "envoy.filters.network.http_connection_manager"
)

func extractRdsResourceNames(listener *envoy_listener_v3.Listener) ([]string, error) {
	var found []string
	for chainIdx, chain := range listener.FilterChains {
		for filterIdx, filter := range chain.Filters {
			if filter.Name != httpConnectionManagerNewName {
				continue
			}
			hcm, err := decodeHCMFilter(filter)
			if err != nil {
				return nil, fmt.Errorf("filter chain %d, filter %d: %w", chainIdx, filterIdx, err)
			}
			if rds, ok := hcm.RouteSpecifier.(*envoy_http_v3.HttpConnectionManager_Rds); ok && rds.Rds != nil {
				found = append(found, rds.Rds.RouteConfigName)
			}
		}
	}
	return found, nil
}

// decodeHCMFilter returns the HTTP connection manager config of a filter.
func decodeHCMFilter(filter *envoy_listener_v3.Filter) (*envoy_http_v3.HttpConnectionManager, error) {
	tc, ok := filter.ConfigType.(*envoy_listener_v3.Filter_TypedConfig)
	if !ok {
		return nil, fmt.Errorf("the %q filter has an unsupported config type: %T", filter.Name, filter.ConfigType)
	}
	var hcm envoy_http_v3.HttpConnectionManager
	if err := tc.TypedConfig.UnmarshalTo(&hcm); err != nil {
		return nil, err
	}
	return &hcm, nil
}

// findHCMFilter returns the index of the first HTTP connection manager filter
// of a filter chain. It accepts the old and the new filter name. It returns
// -1 when the chain has no such filter.
func findHCMFilter(chain *envoy_listener_v3.FilterChain) int {
	for idx, filter := range chain.Filters {
		if filter.Name == httpConnectionManagerOldName || filter.Name == httpConnectionManagerNewName {
			return idx
		}
	}
	return -1
}

// injectHTTPFilterOnFilterChains finds the HTTP connection manager L4 filter
// of each filter chain and puts the RBAC filter first in it.
func injectHTTPFilterOnFilterChains(
	listener *envoy_listener_v3.Listener,
	authzFilter *envoy_http_v3.HttpFilter,
	rn *structs.RequestNormalizationMeshConfig,
) error {
	for chainIdx, chain := range listener.FilterChains {
		hcmFilterIdx := findHCMFilter(chain)
		if hcmFilterIdx < 0 {
			return fmt.Errorf(
				"filter chain %d lacks either a %q or %q filter",
				chainIdx,
				httpConnectionManagerOldName,
				httpConnectionManagerNewName,
			)
		}
		hcmFilter := chain.Filters[hcmFilterIdx]
		hcm, err := decodeHCMFilter(hcmFilter)
		if err != nil {
			return fmt.Errorf("filter chain %d: %w", chainIdx, err)
		}

		// The authz filter goes before all the other filters.
		hcm.HttpFilters = append([]*envoy_http_v3.HttpFilter{authzFilter}, hcm.HttpFilters...)

		// The authz filter must see the normalized path. The mesh config entry
		// sets the normalization, not the user listener (CVE-2024-10005).
		applyRequestNormalization(hcm, rn)

		// Keep the changed filter.
		newFilter, err := makeFilter(hcmFilter.Name, hcm)
		if err != nil {
			return err
		}
		chain.Filters[hcmFilterIdx] = newFilter
	}
	return nil
}

// injectConnectTLSForPublicListener adds the TLS context to a public listener.
// Use it only for the public listeners of a connect proxy. The TLS context
// verifies the client against the root certificates of all the peers that
// can dial this proxy.
func (s *ResourceGenerator) injectConnectTLSForPublicListener(cfgSnap *proxycfg.ConfigSnapshot, listener *envoy_listener_v3.Listener) error {
	transportSocket, err := createDownstreamTransportSocketForConnectTLS(cfgSnap, cfgSnap.PeeringTrustBundles())
	if err != nil {
		return err
	}

	for idx := range listener.FilterChains {
		listener.FilterChains[idx].TransportSocket = transportSocket
	}
	return nil
}

func getAlpnProtocols(protocol string) []string {
	switch protocol {
	case protocolGRPC, protocolHTTP2:
		return []string{"h2", "http/1.1"}
	case protocolHTTP:
		return []string{"http/1.1"}
	default:
		return nil
	}
}

func createDownstreamTransportSocketForConnectTLS(cfgSnap *proxycfg.ConfigSnapshot, peerBundles []*pbpeering.PeeringTrustBundle) (*envoy_core_v3.TransportSocket, error) {
	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
	case structs.ServiceKindMeshGateway:
	default:
		return nil, fmt.Errorf("cannot inject peering trust bundles for kind %q", cfgSnap.Kind)
	}

	// The protocol of the service sets the ALPN protocols of the listener. On
	// a config error, the parse function returns the default config. So the
	// listener gets the default protocol.
	// semscope: allow(NASA-P10-07) a config error gives the default protocol
	cfg, _ := ParseProxyConfig(cfgSnap.Proxy.Config) //nolint:errcheck // A config error gives the default protocol.

	// Create TLS validation context for mTLS with leaf certificate and root certs.
	tlsContext := makeCommonTLSContext(
		cfgSnap.Leaf(),
		cfgSnap.RootPEMs(),
		makeTLSParametersFromProxyTLSConfig(cfgSnap.MeshConfigTLSIncoming()),
	)

	if tlsContext != nil {
		tlsContext.AlpnProtocols = getAlpnProtocols(cfg.Protocol)
	}

	// When the service has exports to peered clusters, add their trust bundles.
	if err := injectPeerTrustBundles(tlsContext, cfgSnap.Roots.TrustDomain, cfgSnap.RootPEMs(), peerBundles); err != nil {
		return nil, err
	}

	return makeDownstreamTLSTransportSocket(&envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext:         tlsContext,
		RequireClientCertificate: makeBoolValue(true),
	})
}

// injectPeerTrustBundles makes a downstream TLS context trust the CA roots of
// the peers in peerBundles, and the local roots. It does nothing when
// peerBundles is empty.
func injectPeerTrustBundles(
	tlsContext *envoy_tls_v3.CommonTlsContext,
	trustDomain, rootPEMs string,
	peerBundles []*pbpeering.PeeringTrustBundle,
) error {
	if len(peerBundles) == 0 {
		return nil
	}
	if tlsContext == nil {
		return fmt.Errorf("no TLS context for the peer trust bundles")
	}
	spiffeConfig, err := makeSpiffeValidatorConfig(trustDomain, rootPEMs, peerBundles)
	if err != nil {
		return err
	}

	typ, ok := tlsContext.ValidationContextType.(*envoy_tls_v3.CommonTlsContext_ValidationContext)
	if !ok {
		return fmt.Errorf("unexpected type for TLS context validation: %T", tlsContext.ValidationContextType)
	}

	// makeCommonTLSContext sets the local CA roots as the TrustedCA. The SPIFFE
	// validator config also has the local roots, so remove TrustedCA.
	typ.ValidationContext.TrustedCa = nil
	typ.ValidationContext.CustomValidatorConfig = &envoy_core_v3.TypedExtensionConfig{
		// The typed config name is hard-coded because it is not available as a wellknown var in the control plane lib.
		Name:        "envoy.tls.cert_validator.spiffe",
		TypedConfig: spiffeConfig,
	}
	return nil
}

// makeSpiffeValidatorConfig returns a SPIFFECertValidatorConfig. The config
// verifies the certificates from other trust domains. With cluster peering,
// each peered cluster can have its own certificate authority. So one set of
// root CA certificates cannot verify all the mTLS client certificates. The
// roots that verify a certificate come from the trust domain of the
// certificate.
func makeSpiffeValidatorConfig(trustDomain, roots string, peerBundles []*pbpeering.PeeringTrustBundle) (*anypb.Any, error) {
	// Store the trust bundle for the local trust domain.
	bundles := map[string]string{trustDomain: roots}

	// Store the trust bundle of each peer that gets this proxy as an export.
	// Then the proxy can verify the traffic from other trust domains.
	for _, b := range peerBundles {
		var pems string
		for _, pem := range b.RootPEMs {
			pems += lib.EnsureTrailingNewline(pem)
		}
		bundles[b.TrustDomain] = pems
	}

	cfg := &envoy_tls_v3.SPIFFECertValidatorConfig{
		TrustDomains: make([]*envoy_tls_v3.SPIFFECertValidatorConfig_TrustDomain, 0, len(bundles)),
	}

	for domain, bundle := range bundles {
		cfg.TrustDomains = append(cfg.TrustDomains, &envoy_tls_v3.SPIFFECertValidatorConfig_TrustDomain{
			Name: domain,
			TrustBundle: &envoy_core_v3.DataSource{
				Specifier: &envoy_core_v3.DataSource_InlineString{
					InlineString: bundle,
				},
			},
		})
	}

	// Sort the trust domains so that the output is stable. This helps the
	// tests. It also stops Envoy from a drain of the listener when only the
	// order changes.
	sort.Slice(cfg.TrustDomains, func(i int, j int) bool {
		return cfg.TrustDomains[i].Name < cfg.TrustDomains[j].Name
	})
	return anypb.New(cfg)
}

func (s *ResourceGenerator) makeInboundListener(cfgSnap *proxycfg.ConfigSnapshot) (proto.Message, error) {
	name := xdscommon.PublicListenerName
	cfg, err := ParseProxyConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}

	// This selects the L4 or the L7 intention checks.
	useHTTPFilter := structs.IsProtocolHTTPLike(cfg.Protocol)

	// A public listener from the user config replaces the default listener.
	if cfg.PublicListenerJSON != "" {
		return s.makeUserPublicListener(cfgSnap, cfg.PublicListenerJSON, useHTTPFilter)
	}

	// A bind port replaces the port of the proxy service.
	port := cfgSnap.Port
	if cfg.BindPort != 0 {
		port = cfg.BindPort
	}
	l := makeListener(&makeListenerOpts{
		name:       name,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       publicBindAddress(cfgSnap, &cfg),
		port:       port,
		direction:  envoy_core_v3.TrafficDirection_INBOUND,
		logger:     s.Logger,
	})
	s.injectConnectionBalanceConfig(cfg.BalanceInboundConnections, l)

	filterOpts, err := s.makeInboundFilterOpts(cfgSnap, &cfg, name, useHTTPFilter)
	if err != nil {
		return nil, err
	}
	chain, err := makeInboundFilterChain(cfg.MaxInboundConnections, filterOpts)
	if err != nil {
		return nil, err
	}
	l.FilterChains = []*envoy_listener_v3.FilterChain{chain}

	if err := s.finalizePublicListenerFromConfig(l, cfgSnap, useHTTPFilter); err != nil {
		return nil, fmt.Errorf("failed to attach OpenMiso filters and TLS context to custom public listener: %w", err)
	}
	if err := s.addPermissiveFilterChain(cfgSnap, l, filterOpts); err != nil {
		return nil, err
	}
	return l, nil
}

// publicBindAddress returns the bind address of the public listeners of a
// proxy. This is the bind address of the config, else the address of the
// proxy service, else all the addresses.
func publicBindAddress(cfgSnap *proxycfg.ConfigSnapshot, cfg *ProxyConfig) string {
	if cfg.BindAddress != "" {
		return cfg.BindAddress
	}
	if cfgSnap.Address != "" {
		return cfgSnap.Address
	}
	return "0.0.0.0"
}

// makeUserPublicListener returns the public listener of the user config. For
// an HTTP-like service, it tries to add the RBAC HTTP filter. When that is
// not possible, the listener gets the RBAC network filter.
func (s *ResourceGenerator) makeUserPublicListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	listenerJSON string,
	useHTTPFilter bool,
) (proto.Message, error) {
	l, err := makeListenerFromUserConfig(listenerJSON)
	if err != nil {
		return nil, err
	}

	if useHTTPFilter {
		httpAuthzFilter, err := makeInboundRBACHTTPFilter(cfgSnap)
		if err != nil {
			return nil, err
		}

		if err := injectHTTPFilterOnFilterChains(l, httpAuthzFilter, incomingRequestNormalization(cfgSnap)); err != nil {
			s.Logger.Warn(
				"could not inject the HTTP RBAC filter to enforce intentions on user-provided "+
					"'envoy_public_listener_json' config; falling back on the RBAC network filter instead",
				"proxy", cfgSnap.ProxyID,
				"error", err,
			)
			useHTTPFilter = false
		}
	}

	if err := s.finalizePublicListenerFromConfig(l, cfgSnap, useHTTPFilter); err != nil {
		return nil, fmt.Errorf("failed to attach OpenMiso filters and TLS context to custom public listener: %w", err)
	}
	return l, nil
}

// makeInboundRBACHTTPFilter returns the RBAC HTTP filter of the intentions of
// the proxy.
func makeInboundRBACHTTPFilter(cfgSnap *proxycfg.ConfigSnapshot) (*envoy_http_v3.HttpFilter, error) {
	return makeRBACHTTPFilter(
		cfgSnap.ConnectProxy.Intentions,
		cfgSnap.IntentionDefaultAllow,
		localRBACInfo(cfgSnap),
		cfgSnap.ConnectProxy.InboundPeerTrustBundles,
		cfgSnap.JWTProviders,
	)
}

// makeInboundFilterOpts returns the filter options of the inbound listener.
// For an HTTP-like service, the options include the HTTP authorization
// filters.
func (s *ResourceGenerator) makeInboundFilterOpts(
	cfgSnap *proxycfg.ConfigSnapshot,
	cfg *ProxyConfig,
	name string,
	useHTTPFilter bool,
) (*listenerFilterOpts, error) {
	var tracing *envoy_http_v3.HttpConnectionManager_Tracing
	if cfg.ListenerTracingJSON != "" {
		var err error
		if tracing, err = makeTracingFromUserConfig(cfg.ListenerTracingJSON); err != nil {
			s.Logger.Warn("failed to parse ListenerTracingJSON config", "error", err)
		}
	}

	opts := &listenerFilterOpts{
		protocol:         cfg.Protocol,
		filterName:       name,
		routeName:        name,
		cluster:          xdscommon.LocalAppClusterName,
		requestTimeoutMs: cfg.LocalRequestTimeoutMs,
		idleTimeoutMs:    cfg.LocalIdleTimeoutMs,
		tracing:          tracing,
		accessLogs:       &cfgSnap.Proxy.AccessLogs,
		logger:           s.Logger,
	}
	if useHTTPFilter {
		if err := addInboundHTTPFilters(cfgSnap, opts); err != nil {
			return nil, err
		}
	}
	return opts, nil
}

// addInboundHTTPFilters adds the HTTP authorization filters of the inbound
// listener to opts. These are the JWT filter and the RBAC filter. With XFCC,
// a filter also copies the XFCC fields into the dynamic metadata.
func addInboundHTTPFilters(cfgSnap *proxycfg.ConfigSnapshot, opts *listenerFilterOpts) error {
	jwtFilter, err := makeJWTAuthFilter(cfgSnap.JWTProviders, cfgSnap.ConnectProxy.Intentions)
	if err != nil {
		return err
	}
	rbacFilter, err := makeInboundRBACHTTPFilter(cfgSnap)
	if err != nil {
		return err
	}
	opts.httpAuthzFilters = []*envoy_http_v3.HttpFilter{}
	if jwtFilter != nil {
		opts.httpAuthzFilters = append(opts.httpAuthzFilters, jwtFilter)
	}
	opts.httpAuthzFilters = append(opts.httpAuthzFilters, rbacFilter)
	opts.requestNormalization = incomingRequestNormalization(cfgSnap)

	meshConfig := cfgSnap.MeshConfig()
	if meshConfig != nil && meshConfig.HTTP != nil && meshConfig.HTTP.SanitizeXForwardedClientCert {
		return nil
	}
	// gRPC uses HTTP/2 headers, so the same XFCC rules apply. The RBAC rules of
	// peered L7 intentions need the header for gRPC too.
	setInboundXFCC(opts, expectPeeredXFCC(
		cfgSnap.ConnectProxy.Intentions, true, cfgSnap.ConnectProxy.InboundPeerTrustBundles))

	addMeta, err := parseXFCCToDynamicMetaHTTPFilter()
	if err != nil {
		return err
	}
	opts.httpAuthzFilters = append(opts.httpAuthzFilters, addMeta)
	return nil
}

// makeInboundFilterChain returns the filter chain of the inbound listener.
// When maxInbound is more than 0, a connection limit filter comes first.
func makeInboundFilterChain(maxInbound int, opts *listenerFilterOpts) (*envoy_listener_v3.FilterChain, error) {
	chain := &envoy_listener_v3.FilterChain{}
	if maxInbound > 0 {
		connectionLimitFilter, err := makeConnectionLimitFilter(maxInbound)
		if err != nil {
			return nil, err
		}
		chain.Filters = append(chain.Filters, connectionLimitFilter)
	}

	filter, err := makeListenerFilter(opts)
	if err != nil {
		return nil, err
	}
	chain.Filters = append(chain.Filters, filter)
	return chain, nil
}

// addPermissiveFilterChain adds the filter chain of the permissive mTLS mode
// to the inbound listener of a transparent proxy. The chain matches on the
// service port. It sends the traffic to the application without changes.
func (s *ResourceGenerator) addPermissiveFilterChain(
	cfgSnap *proxycfg.ConfigSnapshot,
	l *envoy_listener_v3.Listener,
	filterOpts *listenerFilterOpts,
) error {
	if cfgSnap.Proxy.Mode != structs.ProxyModeTransparent ||
		cfgSnap.Proxy.MutualTLSMode != structs.MutualTLSModePermissive {
		return nil
	}

	chain, err := makePermissiveFilterChain(cfgSnap, filterOpts)
	if err != nil {
		return fmt.Errorf("unable to add permissive mtls filter chain: %w", err)
	}
	if chain == nil {
		s.Logger.Debug("no service port defined for service in permissive mTLS mode; not adding filter chain for non-mTLS traffic")
		return nil
	}
	l.FilterChains = append(l.FilterChains, chain)

	// With tproxy, the REDIRECT iptables target changes the destination of
	// each packet that comes in. The new destination is the proxy IP and port
	// (for example 127.0.0.1:20000). The original_dst filter gets the
	// original destination address back.
	originalDstFilter, err := makeEnvoyListenerFilter("envoy.filters.listener.original_dst", &envoy_original_dst_v3.OriginalDst{})
	if err != nil {
		return err
	}
	l.ListenerFilters = append(l.ListenerFilters, originalDstFilter)
	return nil
}

func makePermissiveFilterChain(cfgSnap *proxycfg.ConfigSnapshot, base *listenerFilterOpts) (*envoy_listener_v3.FilterChain, error) {
	servicePort := cfgSnap.Proxy.LocalServicePort
	if servicePort <= 0 {
		// Without a service port, the service does not accept traffic. So the
		// proxy does not listen for non-mTLS traffic.
		return nil, nil
	}

	opts := *base
	opts.statPrefix += "permissive_"
	filter, err := makeTCPProxyFilter(&opts)
	if err != nil {
		return nil, err
	}

	chain := &envoy_listener_v3.FilterChain{
		Name: xdscommon.PermissiveMTLSFilterChainName,
		FilterChainMatch: &envoy_listener_v3.FilterChainMatch{
			DestinationPort: makeUint32Value(servicePort),
		},
		Filters: []*envoy_listener_v3.Filter{filter},
	}
	return chain, nil
}

// finalizePublicListenerFromConfig adds the OpenMiso filters to the filter
// chains of a public listener. It adds the L4 authorization filter when
// useHTTPFilter is false, and always the TLS context. It returns an error when a step
// fails. Then the listener never goes out without its authorization filter
// and its TLS context.
func (s *ResourceGenerator) finalizePublicListenerFromConfig(l *envoy_listener_v3.Listener, cfgSnap *proxycfg.ConfigSnapshot, useHTTPFilter bool) error {
	if !useHTTPFilter {
		if err := s.injectConnectFilters(cfgSnap, l); err != nil {
			return err
		}
	}
	return s.injectConnectTLSForPublicListener(cfgSnap, l)
}

func (s *ResourceGenerator) makeExposedCheckListener(cfgSnap *proxycfg.ConfigSnapshot, cluster string, path *structs.ExposePath) (proto.Message, error) {
	cfg, err := ParseProxyConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}

	// Remove the special characters from the path, so that the name is valid
	// and probably unique.
	strippedPath := stripNonAlphanumeric(path.Path)
	l := makeListener(&makeListenerOpts{
		name:       "exposed_path_" + strippedPath,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       publicBindAddress(cfgSnap, &cfg),
		port:       path.ListenerPort,
		direction:  envoy_core_v3.TrafficDirection_INBOUND,
		logger:     s.Logger,
	})

	filterName := fmt.Sprintf("exposed_path_filter_%s_%d", strippedPath, path.ListenerPort)
	f, err := makeListenerFilter(&listenerFilterOpts{
		useRDS:     false,
		protocol:   path.Protocol,
		filterName: filterName,
		routeName:  filterName,
		cluster:    cluster,
		statPrefix: "",
		routePath:  path.Path,
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		logger:     s.Logger,
		// The exposed check listener has no tracing config.
	})
	if err != nil {
		return nil, err
	}

	chain := &envoy_listener_v3.FilterChain{
		Filters: []*envoy_listener_v3.Filter{f},
	}

	// For the registered checks, permit only traffic from localhost and from
	// the advertise address of the agent.
	if path.ParsedFromCheck {
		ranges, err := s.exposedCheckSourceRanges()
		if err != nil {
			return nil, err
		}
		chain.FilterChainMatch = &envoy_listener_v3.FilterChainMatch{
			SourcePrefixRanges: ranges,
		}
	}

	l.FilterChains = []*envoy_listener_v3.FilterChain{chain}
	return l, nil
}

// exposedCheckSourceRanges returns the source ranges of the exposed path of a
// check: localhost and the LAN advertise address of the agent. When the
// kernel supports IPv6, the ranges also include ::1.
func (s *ResourceGenerator) exposedCheckSourceRanges() ([]*envoy_core_v3.CidrRange, error) {
	// The range of the advertise address matches only that address. The
	// prefix length is 32 bits for IPv4 and 128 bits for IPv6.
	advertise := s.CfgFetcher.AdvertiseAddrLAN()
	advertiseLen := 32
	if ip := net.ParseIP(advertise); ip != nil && strings.Contains(advertise, ":") {
		advertiseLen = 128
	}

	ranges := make([]*envoy_core_v3.CidrRange, 0, 3)
	ranges = append(ranges,
		&envoy_core_v3.CidrRange{AddressPrefix: localhostIPv4, PrefixLen: makeUint32Value(8)},
		&envoy_core_v3.CidrRange{AddressPrefix: advertise, PrefixLen: makeUint32Value(advertiseLen)},
	)

	ok, err := kernelSupportsIPv6()
	if err != nil {
		return nil, err
	}
	if ok {
		ranges = append(ranges,
			&envoy_core_v3.CidrRange{AddressPrefix: "::1", PrefixLen: makeUint32Value(128)},
		)
	}
	return ranges, nil
}

// stripNonAlphanumeric removes each character that is not an ASCII letter or
// an ASCII digit.
func stripNonAlphanumeric(str string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, str)
}

func (s *ResourceGenerator) makeTerminatingGatewayListener(
	cfgSnap *proxycfg.ConfigSnapshot,
	name, addr string,
	port int,
) (*envoy_listener_v3.Listener, error) {
	l := makeListener(&makeListenerOpts{
		name:       name,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       addr,
		port:       port,
		direction:  envoy_core_v3.TrafficDirection_INBOUND,
		logger:     s.Logger,
	})

	tlsInspector, err := makeTLSInspectorListenerFilter()
	if err != nil {
		return nil, err
	}
	l.ListenerFilters = []*envoy_listener_v3.ListenerFilter{tlsInspector}

	serviceChains, err := s.makeTerminatingServiceChains(cfgSnap)
	if err != nil {
		return nil, err
	}
	destinationChains, err := s.makeTerminatingDestinationChains(cfgSnap)
	if err != nil {
		return nil, err
	}
	l.FilterChains = slices.Concat(serviceChains, destinationChains)

	// Sort the chains by the matched name. Then add the fallback chain.
	// The chains are independent, but Envoy needs an order. With a random
	// order, Envoy replaces the listener on each xDS update. The sort does
	// not change how the chains operate, and it stops the listener churn.
	sort.Slice(l.FilterChains, func(i, j int) bool {
		return l.FilterChains[i].FilterChainMatch.ServerNames[0] < l.FilterChains[j].FilterChainMatch.ServerNames[0]
	})

	fallback, err := s.makeTerminatingFallbackChain(cfgSnap, name)
	if err != nil {
		return nil, err
	}
	l.FilterChains = append(l.FilterChains, fallback)
	return l, nil
}

// terminatingServiceProtocol returns the protocol of a service or a
// destination of a terminating gateway. A config error gives only a warning.
// The kind is "service" or "destination", for the log.
func (s *ResourceGenerator) terminatingServiceProtocol(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	kind string,
) string {
	svcConfig := cfgSnap.TerminatingGateway.ServiceConfigs[svc]
	cfg, err := ParseProxyConfig(svcConfig.ProxyConfig)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn(
			"failed to parse Connect.Proxy.Config for linked "+kind,
			kind, svc.String(),
			"error", err,
		)
	}
	return cfg.Protocol
}

// makeTerminatingServiceChains returns a filter chain for each linked service
// of a terminating gateway. A chain matches on the SNI of its cluster. A
// service with a service-resolver also gets a chain for each subset.
func (s *ResourceGenerator) makeTerminatingServiceChains(cfgSnap *proxycfg.ConfigSnapshot) ([]*envoy_listener_v3.FilterChain, error) {
	tgw := &cfgSnap.TerminatingGateway
	var chains []*envoy_listener_v3.FilterChain
	for _, svc := range tgw.ValidServices() {
		opts := terminatingGatewayFilterChainOpts{
			service:          svc,
			intentions:       tgw.Intentions[svc],
			protocol:         s.terminatingServiceProtocol(cfgSnap, svc, "service"),
			peerTrustBundles: tgw.InboundPeerTrustBundles[svc],
		}

		// The resolver is optional. The empty name is the cluster of the
		// service.
		subsets := []string{""}
		if resolver, ok := tgw.ServiceResolvers[svc]; ok {
			for subsetName := range resolver.Subsets {
				subsets = append(subsets, subsetName)
			}
		}

		for _, subset := range subsets {
			opts.cluster = connect.ServiceSNI(svc.Name, subset, svc.NamespaceOrDefault(),
				svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)
			chain, err := s.makeFilterChainTerminatingGateway(cfgSnap, &opts)
			if err != nil {
				return nil, fmt.Errorf("failed to make filter chain for cluster %q: %w", opts.cluster, err)
			}
			chains = append(chains, chain)
		}
	}
	return chains, nil
}

// makeTerminatingDestinationChains returns a filter chain for each address of
// each linked destination of a terminating gateway.
func (s *ResourceGenerator) makeTerminatingDestinationChains(cfgSnap *proxycfg.ConfigSnapshot) ([]*envoy_listener_v3.FilterChain, error) {
	tgw := &cfgSnap.TerminatingGateway
	var chains []*envoy_listener_v3.FilterChain
	for _, svc := range tgw.ValidDestinations() {
		dest := &tgw.ServiceConfigs[svc].Destination
		opts := terminatingGatewayFilterChainOpts{
			service:          svc,
			intentions:       tgw.Intentions[svc],
			protocol:         s.terminatingServiceProtocol(cfgSnap, svc, "destination"),
			port:             dest.Port,
			peerTrustBundles: tgw.InboundPeerTrustBundles[svc],
		}
		for _, address := range dest.Addresses {
			opts.cluster = clusterNameForDestination(cfgSnap, svc.Name, address, svc.NamespaceOrDefault(), svc.PartitionOrDefault())
			opts.address = address
			chain, err := s.makeFilterChainTerminatingGateway(cfgSnap, &opts)
			if err != nil {
				return nil, fmt.Errorf("failed to make filter chain for cluster %q: %w", opts.cluster, err)
			}
			chains = append(chains, chain)
		}
	}
	return chains, nil
}

// makeTerminatingFallbackChain returns the catch-all filter chain of a
// terminating gateway. With this chain, the listener is present, so that the
// health checks pass. The chains of the known endpoints match first, so Envoy
// resets the connections that get to this chain.
func (s *ResourceGenerator) makeTerminatingFallbackChain(cfgSnap *proxycfg.ConfigSnapshot, name string) (*envoy_listener_v3.FilterChain, error) {
	tcpProxy, err := makeTCPProxyFilter(&listenerFilterOpts{
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		cluster:    "",
		filterName: name,
		logger:     s.Logger,
		statPrefix: "terminating_gateway.",
	})
	if err != nil {
		return nil, err
	}

	sniCluster, err := makeSNIClusterFilter()
	if err != nil {
		return nil, err
	}

	return &envoy_listener_v3.FilterChain{
		Filters: []*envoy_listener_v3.Filter{sniCluster, tcpProxy},
	}, nil
}

type terminatingGatewayFilterChainOpts struct {
	cluster          string
	service          structs.ServiceName
	intentions       structs.SimplifiedIntentions
	protocol         string
	address          string // only for the destination listeners
	port             int    // only for the destination listeners
	peerTrustBundles []*pbpeering.PeeringTrustBundle
}

func (s *ResourceGenerator) makeFilterChainTerminatingGateway(
	cfgSnap *proxycfg.ConfigSnapshot,
	tgtwyOpts *terminatingGatewayFilterChainOpts,
) (*envoy_listener_v3.FilterChain, error) {
	transportSocket, err := makeTerminatingTransportSocket(cfgSnap, tgtwyOpts)
	if err != nil {
		return nil, err
	}

	filterChain := &envoy_listener_v3.FilterChain{
		FilterChainMatch: makeSNIFilterChainMatch(tgtwyOpts.cluster),
		Filters:          make([]*envoy_listener_v3.Filter, 0, 3),
		TransportSocket:  transportSocket,
	}

	// This selects the L4 or the L7 intention checks.
	useHTTPFilter := structs.IsProtocolHTTPLike(tgtwyOpts.protocol)

	// For L4, the first filter does the intention checks.
	if !useHTTPFilter {
		authFilter, rbacErr := makeRBACNetworkFilter(
			tgtwyOpts.intentions,
			cfgSnap.IntentionDefaultAllow,
			localRBACInfo(cfgSnap),
			tgtwyOpts.peerTrustBundles,
		)
		if rbacErr != nil {
			return nil, rbacErr
		}
		filterChain.Filters = append(filterChain.Filters, authFilter)
	}

	// The last filter is the proxy. For L4 this is a TCP proxy. For L7 this is
	// a minimal HTTP proxy that only holds the HTTP filter of the intention
	// checks.
	svc := tgtwyOpts.service
	opts := listenerFilterOpts{
		protocol:   tgtwyOpts.protocol,
		filterName: fmt.Sprintf("%s.%s.%s.%s", svc.Name, svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter),
		routeName:  tgtwyOpts.cluster, // Each cluster has its own route config.
		cluster:    tgtwyOpts.cluster,
		statPrefix: "upstream.",
		tracing:    s.gatewayListenerTracing(cfgSnap),
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		logger:     s.Logger,
	}
	if useHTTPFilter {
		if httpErr := addTerminatingHTTPFilters(cfgSnap, tgtwyOpts, &opts); httpErr != nil {
			return nil, httpErr
		}
	}

	filter, err := makeListenerFilter(&opts)
	if err != nil {
		s.Logger.Error("failed to make listener", "cluster", tgtwyOpts.cluster, "error", err)
		return nil, err
	}
	filterChain.Filters = append(filterChain.Filters, filter)
	return filterChain, nil
}

// makeTerminatingTransportSocket returns the downstream TLS transport socket
// of a filter chain of a terminating gateway. The socket uses the leaf of the
// service and requires a client certificate.
func makeTerminatingTransportSocket(
	cfgSnap *proxycfg.ConfigSnapshot,
	tgtwyOpts *terminatingGatewayFilterChainOpts,
) (*envoy_core_v3.TransportSocket, error) {
	tlsContext := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext: makeCommonTLSContext(
			cfgSnap.TerminatingGateway.ServiceLeaves[tgtwyOpts.service],
			cfgSnap.RootPEMs(),
			makeTLSParametersFromProxyTLSConfig(cfgSnap.MeshConfigTLSIncoming()),
		),
		RequireClientCertificate: makeBoolValue(true),
	}
	// Clients in a peered cluster use certificates of the CA of the peer.
	err := injectPeerTrustBundles(tlsContext.CommonTlsContext, cfgSnap.Roots.TrustDomain,
		cfgSnap.RootPEMs(), tgtwyOpts.peerTrustBundles)
	if err != nil {
		return nil, err
	}
	return makeDownstreamTLSTransportSocket(tlsContext)
}

// gatewayListenerTracing returns the tracing config of the listeners of a
// gateway. A config error gives only a warning, and then the result is nil.
func (s *ResourceGenerator) gatewayListenerTracing(cfgSnap *proxycfg.ConfigSnapshot) *envoy_http_v3.HttpConnectionManager_Tracing {
	proxyCfg, err := ParseProxyConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}
	if proxyCfg.ListenerTracingJSON == "" {
		return nil
	}
	tracing, err := makeTracingFromUserConfig(proxyCfg.ListenerTracingJSON)
	if err != nil {
		s.Logger.Warn("failed to parse ListenerTracingJSON config", "error", err)
		return nil
	}
	return tracing
}

// addTerminatingHTTPFilters sets the L7 options of a filter chain of a
// terminating gateway. The chain uses RDS and the RBAC HTTP filter. Without
// the XFCC sanitize option of the mesh, the chain also sets the XFCC header.
func addTerminatingHTTPFilters(
	cfgSnap *proxycfg.ConfigSnapshot,
	tgtwyOpts *terminatingGatewayFilterChainOpts,
	opts *listenerFilterOpts,
) error {
	rbacFilter, err := makeRBACHTTPFilter(
		tgtwyOpts.intentions,
		cfgSnap.IntentionDefaultAllow,
		localRBACInfo(cfgSnap),
		tgtwyOpts.peerTrustBundles,
		cfgSnap.JWTProviders,
	)
	if err != nil {
		return err
	}

	opts.httpAuthzFilters = []*envoy_http_v3.HttpFilter{rbacFilter}
	opts.requestNormalization = incomingRequestNormalization(cfgSnap)
	opts.cluster = ""
	opts.useRDS = true

	meshConfig := cfgSnap.MeshConfig()
	if meshConfig == nil || meshConfig.HTTP == nil || !meshConfig.HTTP.SanitizeXForwardedClientCert {
		// The client of a terminating gateway uses mTLS.
		setInboundXFCC(opts, expectPeeredXFCC(
			tgtwyOpts.intentions, true, tgtwyOpts.peerTrustBundles))
	}
	return nil
}

// localRBACInfo returns the local trust domain, datacenter and partition of
// the proxy, for the RBAC rules.
func localRBACInfo(cfgSnap *proxycfg.ConfigSnapshot) rbacLocalInfo {
	return rbacLocalInfo{
		trustDomain: cfgSnap.Roots.TrustDomain,
		datacenter:  cfgSnap.Datacenter,
		partition:   cfgSnap.ProxyID.PartitionOrDefault(),
	}
}

func (s *ResourceGenerator) makeMeshGatewayListener(name, addr string, port int, cfgSnap *proxycfg.ConfigSnapshot) (*envoy_listener_v3.Listener, error) {
	tlsInspector, err := makeTLSInspectorListenerFilter()
	if err != nil {
		return nil, err
	}
	l := makeListener(&makeListenerOpts{
		name:       name,
		accessLogs: cfgSnap.Proxy.AccessLogs,
		addr:       addr,
		port:       port,
		direction:  envoy_core_v3.TrafficDirection_UNSPECIFIED,
		logger:     s.Logger,
	})
	l.ListenerFilters = []*envoy_listener_v3.ListenerFilter{tlsInspector}

	if l.FilterChains, err = s.meshGatewayPeeredServiceChains(cfgSnap); err != nil {
		return nil, err
	}
	// The listener has one filter chain for each remote datacenter or
	// partition.
	keys := cfgSnap.MeshGateway.GatewayKeys()
	err = s.addMeshGatewayRemoteChains(cfgSnap, l, name, keys)
	if err == nil && meshGatewayWANFederation(cfgSnap) {
		err = s.addMeshGatewayWANFederationChains(cfgSnap, l, name, keys)
	}
	if err == nil {
		err = s.addMeshGatewayPeeringChains(cfgSnap, l, name)
	}
	if err != nil {
		return nil, err
	}

	// The SNI cluster chain has no match, so it catches all the other
	// traffic. It must be the last chain.
	sniClusterChain, err := s.makeMeshGatewaySNIClusterChain(cfgSnap, name)
	if err != nil {
		return nil, err
	}
	l.FilterChains = append(l.FilterChains, sniClusterChain)
	return l, nil
}

// makeMeshGatewaySNIClusterChain returns the catch-all filter chain of a mesh
// gateway. The sni_cluster filter sets the cluster from the SNI, so the TCP
// proxy has no cluster name.
func (s *ResourceGenerator) makeMeshGatewaySNIClusterChain(cfgSnap *proxycfg.ConfigSnapshot, name string) (*envoy_listener_v3.FilterChain, error) {
	sniCluster, err := makeSNIClusterFilter()
	if err != nil {
		return nil, err
	}
	tcpProxy, err := makeTCPProxyFilter(&listenerFilterOpts{
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		cluster:    "",
		filterName: name,
		logger:     s.Logger,
		statPrefix: "mesh_gateway_local.",
	})
	if err != nil {
		return nil, err
	}
	return &envoy_listener_v3.FilterChain{
		Filters: []*envoy_listener_v3.Filter{sniCluster, tcpProxy},
	}, nil
}

// makeTCPProxyChain returns a filter chain with one TCP proxy filter to the
// cluster. The chain matches on the server names.
func (s *ResourceGenerator) makeTCPProxyChain(
	cfgSnap *proxycfg.ConfigSnapshot,
	cluster, filterName, statPrefix string,
	serverNames ...string,
) (*envoy_listener_v3.FilterChain, error) {
	tcpProxy, err := makeTCPProxyFilter(&listenerFilterOpts{
		accessLogs: &cfgSnap.Proxy.AccessLogs,
		cluster:    cluster,
		filterName: filterName,
		logger:     s.Logger,
		statPrefix: statPrefix,
	})
	if err != nil {
		return nil, err
	}
	return &envoy_listener_v3.FilterChain{
		FilterChainMatch: makeSNIFilterChainMatch(serverNames...),
		Filters:          []*envoy_listener_v3.Filter{tcpProxy},
	}, nil
}

// meshGatewayPeeredServiceChains returns a filter chain for each service that
// the mesh gateway exports to peers. A service that is not ready has no chain.
func (s *ResourceGenerator) meshGatewayPeeredServiceChains(cfgSnap *proxycfg.ConfigSnapshot) ([]*envoy_listener_v3.FilterChain, error) {
	var chains []*envoy_listener_v3.FilterChain
	for _, svc := range cfgSnap.MeshGatewayValidExportedServices() {
		peerNames := cfgSnap.MeshGateway.ExportedServicesWithPeers[svc]
		discoChain := cfgSnap.MeshGateway.DiscoveryChain[svc]

		filterChain, err := s.makeMeshGatewayPeerFilterChain(cfgSnap, svc, peerNames, discoChain)
		if err != nil {
			return nil, err
		}
		if filterChain != nil {
			chains = append(chains, filterChain)
		}
	}
	return chains, nil
}

// addMeshGatewayRemoteChains adds a filter chain for each remote datacenter or
// partition of the gateway keys. A chain matches on all the SNI names of the
// remote gateway.
func (s *ResourceGenerator) addMeshGatewayRemoteChains(
	cfgSnap *proxycfg.ConfigSnapshot,
	l *envoy_listener_v3.Listener,
	name string,
	keys []proxycfg.GatewayKey,
) error {
	for _, key := range keys {
		if key.Matches(cfgSnap.Datacenter, cfgSnap.ProxyID.PartitionOrEmpty()) {
			continue // The local gateway has no remote chain.
		}
		clusterName := connect.GatewaySNI(key.Datacenter, key.Partition, cfgSnap.Roots.TrustDomain)
		chain, err := s.makeTCPProxyChain(cfgSnap, clusterName, name+"."+key.String(),
			"mesh_gateway_remote.", "*."+clusterName)
		if err != nil {
			return err
		}
		l.FilterChains = append(l.FilterChains, chain)
	}
	return nil
}

// addMeshGatewayWANFederationChains adds the filter chains of the WAN
// federation over mesh gateways. Each remote datacenter gets a wildcard chain
// to its servers. Each local server gets a chain that matches its own name.
func (s *ResourceGenerator) addMeshGatewayWANFederationChains(
	cfgSnap *proxycfg.ConfigSnapshot,
	l *envoy_listener_v3.Listener,
	name string,
	keys []proxycfg.GatewayKey,
) error {
	for _, key := range keys {
		if key.Datacenter == cfgSnap.Datacenter {
			continue // The local datacenter has no remote chain.
		}
		clusterName := cfgSnap.ServerSNIFn(key.Datacenter, "")
		chain, err := s.makeTCPProxyChain(cfgSnap, clusterName, name+"."+key.String(),
			"mesh_gateway_remote.", "*."+clusterName)
		if err != nil {
			return err
		}
		l.FilterChains = append(l.FilterChains, chain)
	}

	for _, srv := range meshGatewayLocalServers(cfgSnap) {
		clusterName := cfgSnap.ServerSNIFn(cfgSnap.Datacenter, srv.Node.Node)
		chain, err := s.makeTCPProxyChain(cfgSnap, clusterName, name+"."+cfgSnap.Datacenter,
			"mesh_gateway_local_server.", clusterName)
		if err != nil {
			return err
		}
		l.FilterChains = append(l.FilterChains, chain)
	}
	return nil
}

// addMeshGatewayPeeringChains adds the filter chains of the peering control
// plane. When the peers go through the mesh gateways, one chain goes to the
// local servers. Then each outbound peer server cluster gets a chain that
// matches the server name of the peer.
func (s *ResourceGenerator) addMeshGatewayPeeringChains(
	cfgSnap *proxycfg.ConfigSnapshot,
	l *envoy_listener_v3.Listener,
	name string,
) error {
	// The traffic goes to all the local servers, because a peer cannot
	// address one server. Only the local leader handles the peering control
	// plane, so the chain needs a voter. A read replica is never a Raft voter.
	if cfgSnap.MeshConfig().PeerThroughMeshGateways() && haveVoters(meshGatewayLocalServers(cfgSnap)) {
		clusterName := connect.PeeringServerSAN(cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)
		chain, err := s.makeTCPProxyChain(cfgSnap, clusterName, name+"."+cfgSnap.Datacenter,
			"mesh_gateway_local_peering_server.", clusterName)
		if err != nil {
			return err
		}
		l.FilterChains = append(l.FilterChains, chain)
	}

	peerServerChains := make([]*envoy_listener_v3.FilterChain, 0, len(cfgSnap.MeshGateway.PeerServers))
	for serverName := range cfgSnap.MeshGateway.PeerServers {
		chain, err := s.makeTCPProxyChain(cfgSnap, serverName, serverName,
			"mesh_gateway_remote_peering_servers.", serverName)
		if err != nil {
			return err
		}
		peerServerChains = append(peerServerChains, chain)
	}
	// Sort the chains, so that the output is stable and Envoy does not drain
	// the listener.
	sort.Slice(peerServerChains, func(i, j int) bool {
		return peerServerChains[i].FilterChainMatch.ServerNames[0] < peerServerChains[j].FilterChainMatch.ServerNames[0]
	})
	l.FilterChains = append(l.FilterChains, peerServerChains...)
	return nil
}

func (s *ResourceGenerator) makeMeshGatewayPeerFilterChain(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	peerNames []string,
	chain *structs.CompiledDiscoveryChain,
) (*envoy_listener_v3.FilterChain, error) {
	// RDS, the route discovery service of Envoy, is only for HTTP services.
	useHTTPFilter := structs.IsProtocolHTTPLike(chain.Protocol)
	useRDS := useHTTPFilter
	if useHTTPFilter && cfgSnap.MeshGateway.Leaf == nil {
		return nil, nil // The leaf is not ready. Ignore the service.
	}

	var clusterName string
	if !useRDS {
		// Without RDS, the filter chain needs a cluster name. With RDS, the
		// dynamic routes have the cluster names.
		target, err := simpleChainTarget(chain)
		if err != nil {
			return nil, err
		}
		clusterName = meshGatewayExportedClusterNamePrefix + CustomizeClusterName(target.Name, chain)
	}

	uid := proxycfg.NewUpstreamIDFromServiceName(svc)
	filterChain, err := s.makeUpstreamFilterChain(&filterChainOpts{
		accessLogs:           &cfgSnap.Proxy.AccessLogs,
		routeName:            uid.EnvoyID(),
		clusterName:          clusterName,
		filterName:           fmt.Sprintf("%s.%s.%s.%s", chain.ServiceName, chain.Namespace, chain.Partition, chain.Datacenter),
		protocol:             chain.Protocol,
		useRDS:               useRDS,
		statPrefix:           "mesh_gateway_local_peered.",
		forwardClientDetails: true,
		forwardClientPolicy:  envoy_http_v3.HttpConnectionManager_SANITIZE_SET,
	})
	if err != nil {
		return nil, err
	}
	filterChain.FilterChainMatch = &envoy_listener_v3.FilterChainMatch{
		ServerNames: peeredServiceSNIs(cfgSnap, svc, peerNames),
	}

	// The gateway terminates TLS only for an L7 proxy.
	if useHTTPFilter {
		peeredTransportSocket, err := createDownstreamTransportSocketForConnectTLS(cfgSnap,
			meshGatewayPeerBundles(cfgSnap, peerNames))
		if err != nil {
			return nil, err
		}
		filterChain.TransportSocket = peeredTransportSocket
	}
	return filterChain, nil
}

// peeredServiceSNIs returns the SNI name of the service for each peer.
func peeredServiceSNIs(cfgSnap *proxycfg.ConfigSnapshot, svc structs.ServiceName, peerNames []string) []string {
	names := make([]string, 0, len(peerNames))
	for _, peerName := range peerNames {
		names = append(names, connect.PeeredServiceSNI(
			svc.Name,
			svc.NamespaceOrDefault(),
			svc.PartitionOrDefault(),
			peerName,
			cfgSnap.Roots.TrustDomain,
		))
	}
	return names
}

// meshGatewayPeerBundles returns the trust bundles of the peers in peerNames.
func meshGatewayPeerBundles(cfgSnap *proxycfg.ConfigSnapshot, peerNames []string) []*pbpeering.PeeringTrustBundle {
	var bundles []*pbpeering.PeeringTrustBundle
	for _, bundle := range cfgSnap.MeshGateway.PeeringTrustBundles {
		if slices.Contains(peerNames, bundle.PeerName) {
			bundles = append(bundles, bundle)
		}
	}
	return bundles
}

type filterChainOpts struct {
	accessLogs           *structs.AccessLogsConfig
	routeName            string
	clusterName          string
	filterName           string
	protocol             string
	useRDS               bool
	tlsContext           *envoy_tls_v3.DownstreamTlsContext
	statPrefix           string
	forwardClientDetails bool
	forwardClientPolicy  envoy_http_v3.HttpConnectionManager_ForwardClientCertDetails
	tracing              *envoy_http_v3.HttpConnectionManager_Tracing
}

func (s *ResourceGenerator) makeUpstreamFilterChain(opts *filterChainOpts) (*envoy_listener_v3.FilterChain, error) {
	statPrefix := opts.statPrefix
	if statPrefix == "" {
		statPrefix = "upstream."
	}
	filter, err := makeListenerFilter(&listenerFilterOpts{
		useRDS:               opts.useRDS,
		protocol:             opts.protocol,
		filterName:           opts.filterName,
		routeName:            opts.routeName,
		cluster:              opts.clusterName,
		statPrefix:           statPrefix,
		forwardClientDetails: opts.forwardClientDetails,
		forwardClientPolicy:  opts.forwardClientPolicy,
		tracing:              opts.tracing,
		accessLogs:           opts.accessLogs,
		logger:               s.Logger,
	})
	if err != nil {
		return nil, err
	}

	transportSocket, err := makeDownstreamTLSTransportSocket(opts.tlsContext)
	if err != nil {
		return nil, err
	}
	return &envoy_listener_v3.FilterChain{
		Filters: []*envoy_listener_v3.Filter{
			filter,
		},
		TransportSocket: transportSocket,
	}, nil
}

// simpleChainTarget returns the discovery target for a chain with a single node.
// A chain can have a single target if it is for a TCP service or an HTTP service without
// multiple splits/routes/failovers.
func simpleChainTarget(chain *structs.CompiledDiscoveryChain) (*structs.DiscoveryTarget, error) {
	startNode := chain.Nodes[chain.StartNode]
	if startNode == nil {
		return nil, fmt.Errorf("missing first node in compiled discovery chain for: %s", chain.ServiceName)
	}
	if startNode.Type != structs.DiscoveryGraphNodeTypeResolver {
		return nil, fmt.Errorf("expected discovery chain with single node, found unexpected start node: %s", startNode.Type)
	}
	targetID := startNode.Resolver.Target
	return chain.Targets[targetID], nil
}

func (s *ResourceGenerator) getAndModifyUpstreamConfigForListener(
	uid *proxycfg.UpstreamID,
	u *structs.Upstream,
	chain *structs.CompiledDiscoveryChain,
) structs.UpstreamConfig {
	configMap := make(map[string]interface{})
	if u != nil {
		configMap = u.Config
	}
	// The parse has no defaults, so that the chain can set the protocol.
	cfg, err := structs.ParseUpstreamConfigNoDefaults(configMap)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse", "upstream", uid, "error", err)
	}

	if chain != nil && !chain.Default && cfg.EnvoyListenerJSON != "" {
		s.Logger.Warn("ignoring escape hatch setting because already configured for",
			"discovery chain", chain.ServiceName, "upstream", uid, "config", "envoy_listener_json")
		// Remove the setting, so that no later step uses it.
		cfg.EnvoyListenerJSON = ""
	}

	// Keep the protocol in the config, for the callers.
	cfg.Protocol = upstreamListenerProtocol(cfg.Protocol, chain)
	return cfg
}

// upstreamListenerProtocol returns the protocol of an upstream listener: the
// upstream config, else the protocol of the chain, else tcp. Without a chain,
// the protocol is always tcp.
func upstreamListenerProtocol(protocol string, chain *structs.CompiledDiscoveryChain) string {
	if chain == nil {
		return protocolTCP
	}
	if protocol == "" {
		protocol = chain.Protocol
	}
	if protocol == "" {
		return protocolTCP
	}
	return protocol
}

func (s *ResourceGenerator) getAndModifyUpstreamConfigForPeeredListener(
	uid *proxycfg.UpstreamID,
	u *structs.Upstream,
	peerMeta structs.PeeringServiceMeta,
) structs.UpstreamConfig {
	var (
		cfg structs.UpstreamConfig
		err error
	)

	configMap := make(map[string]interface{})
	if u != nil {
		configMap = u.Config
	}

	cfg, err = structs.ParseUpstreamConfigNoDefaults(configMap)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse", "upstream", uid, "error", err)
	}

	// Ignore the protocol in the config of a peer upstream. The remote
	// cluster sets it, and this cluster has no control over it.
	protocol := peerMeta.Protocol
	if protocol == "" {
		protocol = "tcp"
	}

	// set back on the config so that we can use it from return value
	cfg.Protocol = protocol

	if cfg.ConnectTimeoutMs == 0 {
		cfg.ConnectTimeoutMs = 5000
	}

	if cfg.MeshGateway.Mode == "" && u != nil {
		cfg.MeshGateway = u.MeshGateway
	}

	return cfg
}

type listenerFilterOpts struct {
	// All listener filters
	accessLogs *structs.AccessLogsConfig
	cluster    string
	filterName string
	logger     *slog.Logger
	protocol   string
	statPrefix string

	// HTTP listener filter options
	forwardClientDetails bool
	forwardClientPolicy  envoy_http_v3.HttpConnectionManager_ForwardClientCertDetails
	httpAuthzFilters     []*envoy_http_v3.HttpFilter
	idleTimeoutMs        *int
	// removeXFCCForApp removes the XFCC header in the inline route, after the
	// RBAC filter reads it. See setInboundXFCC.
	removeXFCCForApp bool
	// makeInboundListener and the terminating gateway set requestNormalization
	// on each inbound listener that applies intentions (CVE-2024-10005).
	requestNormalization *structs.RequestNormalizationMeshConfig
	requestTimeoutMs     *int
	routeName            string
	routePath            string
	tracing              *envoy_http_v3.HttpConnectionManager_Tracing
	useRDS               bool
}

func makeListenerFilter(opts *listenerFilterOpts) (*envoy_listener_v3.Filter, error) {
	switch opts.protocol {
	case protocolGRPC, protocolHTTP2, protocolHTTP:
		return makeHTTPFilter(opts)
	default:
		if opts.useRDS {
			return nil, fmt.Errorf("RDS is not compatible with the tcp proxy filter")
		}
		if opts.cluster == "" {
			return nil, fmt.Errorf("cluster name is required for a tcp proxy filter")
		}
		return makeTCPProxyFilter(opts)
	}
}

func makeTLSInspectorListenerFilter() (*envoy_listener_v3.ListenerFilter, error) {
	return makeEnvoyListenerFilter("envoy.filters.listener.tls_inspector", &envoy_tls_inspector_v3.TlsInspector{})
}

func makeHTTPInspectorListenerFilter() (*envoy_listener_v3.ListenerFilter, error) {
	return makeEnvoyListenerFilter("envoy.filters.listener.http_inspector", &envoy_extensions_filters_listener_http_inspector_v3.HttpInspector{})
}

func makeSNIFilterChainMatch(sniMatches ...string) *envoy_listener_v3.FilterChainMatch {
	if sniMatches == nil {
		return nil
	}
	return &envoy_listener_v3.FilterChainMatch{
		ServerNames: sniMatches,
	}
}

func makeSNIClusterFilter() (*envoy_listener_v3.Filter, error) {
	return makeFilter("envoy.filters.network.sni_cluster", &envoy_sni_cluster_v3.SniCluster{})
}

func makeTCPProxyFilter(opts *listenerFilterOpts) (*envoy_listener_v3.Filter, error) {
	accessLogs, err := accesslogs.MakeAccessLogs(opts.accessLogs, false)
	if err != nil && opts.logger != nil {
		opts.logger.Warn("could not make access log xds for tcp proxy", "error", err)
	}

	cfg := &envoy_tcp_proxy_v3.TcpProxy{
		AccessLog:        accessLogs,
		ClusterSpecifier: &envoy_tcp_proxy_v3.TcpProxy_Cluster{Cluster: opts.cluster},
		StatPrefix:       makeStatPrefix(opts.statPrefix, opts.filterName),
	}
	return makeFilter("envoy.filters.network.tcp_proxy", cfg)
}

func makeConnectionLimitFilter(limit int) (*envoy_listener_v3.Filter, error) {
	assert.That(limit > 0, "the connection limit must be more than 0")
	cfg := &envoy_connection_limit_v3.ConnectionLimit{
		StatPrefix:     "inbound_connection_limit",
		MaxConnections: wrapperspb.UInt64(uint64(limit)), //nolint:gosec // G115: the assert makes sure that limit is more than 0.
	}
	return makeFilter("envoy.filters.network.connection_limit", cfg)
}

func makeStatPrefix(prefix, filterName string) string {
	// Envoy replaces the colons in the metrics of the clusters, but not in
	// the stat prefix. The dashboards expect that the names are the same, so
	// replace the colons here.
	return prefix + strings.ReplaceAll(filterName, ":", "_")
}

func makeTracingFromUserConfig(configJSON string) (*envoy_http_v3.HttpConnectionManager_Tracing, error) {
	var t envoy_http_v3.HttpConnectionManager_Tracing
	if err := unmarshalUserConfig(configJSON, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func makeHTTPFilter(opts *listenerFilterOpts) (*envoy_listener_v3.Filter, error) {
	router, err := makeEnvoyHTTPFilter("envoy.filters.http.router", &envoy_http_router_v3.Router{})
	if err != nil {
		return nil, err
	}

	accessLogs, err := accesslogs.MakeAccessLogs(opts.accessLogs, false)
	if err != nil && opts.logger != nil {
		opts.logger.Warn("could not make access log xds for http connection manager", "error", err)
	}

	cfg := &envoy_http_v3.HttpConnectionManager{
		AccessLog:   accessLogs,
		StatPrefix:  makeStatPrefix(opts.statPrefix, opts.filterName),
		CodecType:   envoy_http_v3.HttpConnectionManager_AUTO,
		HttpFilters: []*envoy_http_v3.HttpFilter{router},
		// By default, trace no request. The client application can send
		// trace headers that ask for a sample.
		Tracing: &envoy_http_v3.HttpConnectionManager_Tracing{
			RandomSampling: &envoy_type_v3.Percent{Value: 0.0},
		},
		// Enable the WebSocket upgrades for all the HTTP listeners.
		UpgradeConfigs: []*envoy_http_v3.HttpConnectionManager_UpgradeConfig{
			{UpgradeType: "websocket"},
		},
	}
	if opts.tracing != nil {
		cfg.Tracing = opts.tracing
	}
	if err := setHCMRouteSpecifier(cfg, opts); err != nil {
		return nil, err
	}
	if usesHTTP2(opts.protocol) {
		cfg.Http2ProtocolOptions = &envoy_core_v3.Http2ProtocolOptions{}
	}
	if opts.forwardClientDetails {
		setForwardClientDetails(cfg, opts.forwardClientPolicy)
	}

	// As injectConnectFilters does for L4, the authz filter comes first in the
	// HTTP filters of a public listener, so that it stops unauthorized access.
	// Only the gRPC filters come before it.
	if len(opts.httpAuthzFilters) > 0 {
		cfg.HttpFilters = slices.Concat(opts.httpAuthzFilters, cfg.HttpFilters)
	}
	if opts.requestNormalization != nil {
		applyRequestNormalization(cfg, opts.requestNormalization)
	}
	if opts.protocol == protocolGRPC {
		grpcFilters, err := makeGRPCHTTPFilters()
		if err != nil {
			return nil, err
		}
		cfg.HttpFilters = slices.Concat(grpcFilters, cfg.HttpFilters)
	}
	return makeFilter("envoy.filters.network.http_connection_manager", cfg)
}

// setForwardClientDetails sets the XFCC policy of an HTTP connection manager,
// and the client certificate fields that it forwards. Without this, the
// policy is HttpConnectionManager_SANITIZE.
func setForwardClientDetails(
	cfg *envoy_http_v3.HttpConnectionManager,
	policy envoy_http_v3.HttpConnectionManager_ForwardClientCertDetails,
) {
	cfg.ForwardClientCertDetails = policy
	cfg.SetCurrentClientCertDetails = &envoy_http_v3.HttpConnectionManager_SetCurrentClientCertDetails{
		Subject: makeBoolValue(true),
		Cert:    true,
		Chain:   true,
		Dns:     true,
		Uri:     true,
	}
}

// setHCMRouteSpecifier sets the routes of an HTTP connection manager. With
// RDS, the routes come from ADS, and opts must have no cluster. Without RDS,
// an inline route goes to the cluster of opts.
func setHCMRouteSpecifier(cfg *envoy_http_v3.HttpConnectionManager, opts *listenerFilterOpts) error {
	if opts.useRDS {
		if opts.cluster != "" {
			return fmt.Errorf("cannot specify cluster name when using RDS")
		}
		cfg.RouteSpecifier = &envoy_http_v3.HttpConnectionManager_Rds{
			Rds: &envoy_http_v3.Rds{
				RouteConfigName: opts.routeName,
				ConfigSource: &envoy_core_v3.ConfigSource{
					ResourceApiVersion: envoy_core_v3.ApiVersion_V3,
					ConfigSourceSpecifier: &envoy_core_v3.ConfigSource_Ads{
						Ads: &envoy_core_v3.AggregatedConfigSource{},
					},
				},
			},
		}
		return nil
	}

	if opts.cluster == "" {
		return fmt.Errorf("must specify cluster name when not using RDS")
	}
	cfg.RouteSpecifier = &envoy_http_v3.HttpConnectionManager_RouteConfig{
		RouteConfig: &envoy_route_v3.RouteConfiguration{
			Name: opts.routeName,
			VirtualHosts: []*envoy_route_v3.VirtualHost{{
				Name:    opts.filterName,
				Domains: []string{"*"},
				Routes:  []*envoy_route_v3.Route{makeInlineRoute(opts)},
			}},
		},
	}
	return nil
}

// makeInlineRoute returns the inline route to the cluster of opts. The route
// matches all the paths, or only routePath when opts has one.
func makeInlineRoute(opts *listenerFilterOpts) *envoy_route_v3.Route {
	action := &envoy_route_v3.RouteAction{
		ClusterSpecifier: &envoy_route_v3.RouteAction_Cluster{Cluster: opts.cluster},
	}
	if opts.requestTimeoutMs != nil {
		action.Timeout = durationpb.New(time.Duration(*opts.requestTimeoutMs) * time.Millisecond)
	}
	if opts.idleTimeoutMs != nil {
		action.IdleTimeout = durationpb.New(time.Duration(*opts.idleTimeoutMs) * time.Millisecond)
	}

	route := &envoy_route_v3.Route{
		Match: &envoy_route_v3.RouteMatch{
			PathSpecifier: &envoy_route_v3.RouteMatch_Prefix{Prefix: "/"},
		},
		Action: &envoy_route_v3.Route_Route{Route: action},
	}
	if opts.routePath != "" {
		route.Match.PathSpecifier = &envoy_route_v3.RouteMatch_Path{Path: opts.routePath}
	}
	if opts.removeXFCCForApp {
		route.RequestHeadersToRemove = []string{xfccHeader}
	}
	return route
}

// makeGRPCHTTPFilters returns the HTTP filters that come first for a gRPC
// service: the gRPC stats filter, then the gRPC HTTP/1.1 bridge.
func makeGRPCHTTPFilters() ([]*envoy_http_v3.HttpFilter, error) {
	grpcStatsFilter, err := makeEnvoyHTTPFilter(
		"envoy.filters.http.grpc_stats",
		&envoy_grpc_stats_v3.FilterConfig{
			// Envoy 1.14 deprecated the default "stats_for_all_methods=true",
			// and Envoy 1.18 changed it to false. Do not use the default.
			PerMethodStatSpecifier: &envoy_grpc_stats_v3.FilterConfig_StatsForAllMethods{
				StatsForAllMethods: makeBoolValue(true),
			},
		},
	)
	if err != nil {
		return nil, err
	}
	grpcHTTP1Bridge, err := makeEnvoyHTTPFilter(
		"envoy.filters.http.grpc_http1_bridge",
		&envoy_grpc_http1_bridge_v3.Config{},
	)
	if err != nil {
		return nil, err
	}
	return []*envoy_http_v3.HttpFilter{grpcStatsFilter, grpcHTTP1Bridge}, nil
}

func makeEnvoyListenerFilter(name string, cfg proto.Message) (*envoy_listener_v3.ListenerFilter, error) {
	typed, err := anypb.New(cfg)
	if err != nil {
		return nil, err
	}
	return &envoy_listener_v3.ListenerFilter{
		Name:       name,
		ConfigType: &envoy_listener_v3.ListenerFilter_TypedConfig{TypedConfig: typed},
	}, nil
}

func makeFilter(name string, cfg proto.Message) (*envoy_listener_v3.Filter, error) {
	typed, err := anypb.New(cfg)
	if err != nil {
		return nil, err
	}

	return &envoy_listener_v3.Filter{
		Name:       name,
		ConfigType: &envoy_listener_v3.Filter_TypedConfig{TypedConfig: typed},
	}, nil
}

func makeEnvoyHTTPFilter(name string, cfg proto.Message) (*envoy_http_v3.HttpFilter, error) {
	typed, err := anypb.New(cfg)
	if err != nil {
		return nil, err
	}

	return &envoy_http_v3.HttpFilter{
		Name:       name,
		ConfigType: &envoy_http_v3.HttpFilter_TypedConfig{TypedConfig: typed},
	}, nil
}

func makeCommonTLSContext(
	leaf *structs.IssuedCert,
	rootPEMs string,
	tlsParams *envoy_tls_v3.TlsParameters,
) *envoy_tls_v3.CommonTlsContext {
	if rootPEMs == "" {
		return nil
	}
	if tlsParams == nil {
		tlsParams = &envoy_tls_v3.TlsParameters{}
	}

	return &envoy_tls_v3.CommonTlsContext{
		TlsParams: tlsParams,
		TlsCertificates: []*envoy_tls_v3.TlsCertificate{
			{
				CertificateChain: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_InlineString{
						InlineString: lib.EnsureTrailingNewline(leaf.CertPEM),
					},
				},
				PrivateKey: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_InlineString{
						InlineString: lib.EnsureTrailingNewline(leaf.PrivateKeyPEM),
					},
				},
			},
		},
		ValidationContextType: &envoy_tls_v3.CommonTlsContext_ValidationContext{
			ValidationContext: &envoy_tls_v3.CertificateValidationContext{
				// TODO(banks): later for L7 support we may need to configure ALPN here.
				TrustedCa: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_InlineString{
						InlineString: rootPEMs,
					},
				},
			},
		},
	}
}

func makeDownstreamTLSTransportSocket(tlsContext *envoy_tls_v3.DownstreamTlsContext) (*envoy_core_v3.TransportSocket, error) {
	if tlsContext == nil {
		return nil, nil
	}
	return makeTransportSocket("tls", tlsContext)
}

func makeUpstreamTLSTransportSocket(tlsContext *envoy_tls_v3.UpstreamTlsContext) (*envoy_core_v3.TransportSocket, error) {
	if tlsContext == nil {
		return nil, nil
	}
	return makeTransportSocket("tls", tlsContext)
}

func makeTransportSocket(name string, config proto.Message) (*envoy_core_v3.TransportSocket, error) {
	typed, err := anypb.New(config)
	if err != nil {
		return nil, err
	}
	return &envoy_core_v3.TransportSocket{
		Name: name,
		ConfigType: &envoy_core_v3.TransportSocket_TypedConfig{
			TypedConfig: typed,
		},
	}, nil
}

func makeCommonTLSContextFromFiles(caFile, certFile, keyFile string) *envoy_tls_v3.CommonTlsContext {
	ctx := envoy_tls_v3.CommonTlsContext{
		TlsParams: &envoy_tls_v3.TlsParameters{},
	}

	// With a caFile, verify the certificate of the peer.
	if caFile != "" {
		ctx.ValidationContextType = &envoy_tls_v3.CommonTlsContext_ValidationContext{
			ValidationContext: &envoy_tls_v3.CertificateValidationContext{
				TrustedCa: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_Filename{
						Filename: caFile,
					},
				},
			},
		}
	}

	// With a cert file and a key file, present the certificate for mTLS.
	if certFile != "" && keyFile != "" {
		ctx.TlsCertificates = []*envoy_tls_v3.TlsCertificate{
			{
				CertificateChain: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_Filename{
						Filename: certFile,
					},
				},
				PrivateKey: &envoy_core_v3.DataSource{
					Specifier: &envoy_core_v3.DataSource_Filename{
						Filename: keyFile,
					},
				},
			},
		}
	}

	return &ctx
}

func validateListenerTLSConfig(tlsMinVersion types.TLSVersion, cipherSuites []types.TLSCipherSuite) error {
	// Only a connection with TLS 1.2 or earlier has configurable cipher
	// suites. The input checks do not permit other cases. This check stops a
	// later bug.
	if len(cipherSuites) != 0 && !tlsVersionHasConfigurableCipherSuites(tlsMinVersion) {
		return fmt.Errorf("configuring CipherSuites is only applicable to connections negotiated with TLS 1.2 or earlier, TLSMinVersion is set to %s in config", tlsMinVersion)
	}
	return nil
}

// tlsVersionHasConfigurableCipherSuites tells if a minimum TLS version
// permits a cipher suite config. This is true for TLS 1.2 and earlier.
func tlsVersionHasConfigurableCipherSuites(v types.TLSVersion) bool {
	switch v {
	// Remove the unspecified and auto versions if the default minimum version
	// of Envoy becomes TLS 1.3.
	case types.TLSVersionUnspecified, types.TLSVersionAuto,
		types.TLSv1_0, types.TLSv1_1, types.TLSv1_2:
		return true
	default:
		return false
	}
}

func makeTLSParametersFromProxyTLSConfig(tlsConf *structs.MeshDirectionalTLSConfig) *envoy_tls_v3.TlsParameters {
	if tlsConf == nil {
		return &envoy_tls_v3.TlsParameters{}
	}

	return makeTLSParametersFromTLSConfig(tlsConf.TLSMinVersion, tlsConf.TLSMaxVersion, tlsConf.CipherSuites)
}

func makeTLSParametersFromTLSConfig(
	tlsMinVersion types.TLSVersion,
	tlsMaxVersion types.TLSVersion,
	cipherSuites []types.TLSCipherSuite,
) *envoy_tls_v3.TlsParameters {
	tlsParams := envoy_tls_v3.TlsParameters{}

	if tlsMinVersion != types.TLSVersionUnspecified {
		if minVersion, ok := envoyTLSVersion(tlsMinVersion); ok {
			tlsParams.TlsMinimumProtocolVersion = minVersion
		}
	}
	if tlsMaxVersion != types.TLSVersionUnspecified {
		if maxVersion, ok := envoyTLSVersion(tlsMaxVersion); ok {
			tlsParams.TlsMaximumProtocolVersion = maxVersion
		}
	}
	if len(cipherSuites) != 0 {
		tlsParams.CipherSuites = types.MarshalEnvoyTLSCipherSuiteStrings(cipherSuites)
	}

	return &tlsParams
}

// envoyTLSVersion returns the Envoy protocol of a TLS version. It returns
// false for a version that Envoy does not know.
func envoyTLSVersion(v types.TLSVersion) (envoy_tls_v3.TlsParameters_TlsProtocol, bool) {
	switch v {
	case types.TLSVersionAuto:
		return envoy_tls_v3.TlsParameters_TLS_AUTO, true
	case types.TLSv1_0:
		return envoy_tls_v3.TlsParameters_TLSv1_0, true
	case types.TLSv1_1:
		return envoy_tls_v3.TlsParameters_TLSv1_1, true
	case types.TLSv1_2:
		return envoy_tls_v3.TlsParameters_TLSv1_2, true
	case types.TLSv1_3:
		return envoy_tls_v3.TlsParameters_TLSv1_3, true
	default:
		return envoy_tls_v3.TlsParameters_TLS_AUTO, false
	}
}
