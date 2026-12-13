// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// routesFromSnapshot returns the xDS API form of the "routes" of the snapshot.
func (s *ResourceGenerator) routesFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		return s.routesForConnectProxy(cfgSnap)
	case structs.ServiceKindIngressGateway:
		return s.routesForIngressGateway(cfgSnap)
	case structs.ServiceKindAPIGateway:
		return s.routesForAPIGateway(cfgSnap)
	case structs.ServiceKindTerminatingGateway:
		return s.routesForTerminatingGateway(cfgSnap)
	case structs.ServiceKindMeshGateway:
		return s.routesForMeshGateway(cfgSnap)
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}

// routesForConnectProxy returns the xDS API form of the "routes" of the
// snapshot of a connect proxy.
func (s *ResourceGenerator) routesForConnectProxy(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message
	for uid, chain := range cfgSnap.ConnectProxy.DiscoveryChain {
		if chain.Default {
			continue
		}

		explicit := cfgSnap.ConnectProxy.UpstreamConfig[uid].HasLocalPortOrSocket()
		implicit := cfgSnap.ConnectProxy.IsImplicitUpstream(uid)
		if !implicit && !explicit {
			// Skip the discovery chain. It has no known explicit or implicit upstream.
			continue
		}

		virtualHost, err := s.makeUpstreamRouteForDiscoveryChain(cfgSnap, uid, chain, []string{"*"}, false)
		if err != nil {
			return nil, err
		}

		route := newRouteConfiguration(uid.EnvoyID())
		route.VirtualHosts = []*envoy_route_v3.VirtualHost{virtualHost}
		resources = append(resources, route)
	}

	addressesMap, err := connectProxyDestinationAddresses(cfgSnap)
	if err != nil {
		return nil, err
	}
	for routeName, clusters := range addressesMap {
		resources = append(resources, makeNamedAddressesRoute(routeName, clusters))
	}

	// TODO(rb): make sure we don't generate an empty result
	return resources, nil
}

// newRouteConfiguration returns an empty route configuration with the name.
func newRouteConfiguration(name string) *envoy_route_v3.RouteConfiguration {
	return &envoy_route_v3.RouteConfiguration{
		Name: name,
		// ValidateClusters defaults to true when defined statically and false
		// when done via RDS. Re-set the reasonable value of true to prevent
		// null-routing traffic.
		ValidateClusters: makeBoolValue(true),
	}
}

// connectProxyDestinationAddresses returns the addresses of the HTTP
// destinations of a connect proxy. The key of the outer map is the route
// name. The key of the inner map is the cluster name.
func connectProxyDestinationAddresses(cfgSnap *proxycfg.ConfigSnapshot) (map[string]map[string]string, error) {
	addressesMap := make(map[string]map[string]string)
	err := cfgSnap.ConnectProxy.DestinationsUpstream.ForEachKeyE(func(uid proxycfg.UpstreamID) error {
		svcConfig, ok := cfgSnap.ConnectProxy.DestinationsUpstream.Get(uid)
		if !ok || svcConfig == nil {
			return nil
		}
		if !structs.IsProtocolHTTPLike(svcConfig.Protocol) {
			// Only HTTP services can have routes.
			return nil
		}

		for _, address := range svcConfig.Destination.Addresses {
			routeName := clusterNameForDestination(cfgSnap, "~http", strconv.Itoa(svcConfig.Destination.Port), svcConfig.NamespaceOrDefault(), svcConfig.PartitionOrDefault())
			if _, ok := addressesMap[routeName]; !ok {
				addressesMap[routeName] = make(map[string]string)
			}
			// The cluster name is unique for each address and port, so this does not replace a value.
			clusterName := clusterNameForDestination(cfgSnap, svcConfig.Name, address, svcConfig.NamespaceOrDefault(), svcConfig.PartitionOrDefault())
			addressesMap[routeName][clusterName] = address
		}
		return nil
	})
	return addressesMap, err
}

// routesForTerminatingGateway returns the xDS API form of the "routes" of the
// snapshot of a terminating gateway. Each HTTP service gets a default route.
func (s *ResourceGenerator) routesForTerminatingGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	var resources []proto.Message
	for _, svc := range cfgSnap.TerminatingGateway.ValidServices() {
		clusterName := connect.ServiceSNI(svc.Name, "", svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)
		routes, err := s.terminatingGatewayServiceRoutes(cfgSnap, svc, clusterName, true)
		if err != nil {
			return nil, err
		}
		resources = append(resources, routes...)
	}

	for _, svc := range cfgSnap.TerminatingGateway.ValidDestinations() {
		svcConfig := cfgSnap.TerminatingGateway.ServiceConfigs[svc]

		for _, address := range svcConfig.Destination.Addresses {
			clusterName := clusterNameForDestination(cfgSnap, svc.Name, address, svc.NamespaceOrDefault(), svc.PartitionOrDefault())
			routes, err := s.terminatingGatewayServiceRoutes(cfgSnap, svc, clusterName, false)
			if err != nil {
				return nil, err
			}
			resources = append(resources, routes...)
		}
	}

	return resources, nil
}

// terminatingGatewayServiceRoutes returns the routes of one cluster of a
// service of a terminating gateway. It returns no routes when the service
// does not use HTTP.
func (s *ResourceGenerator) terminatingGatewayServiceRoutes(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	clusterName string,
	autoHostRewrite bool,
) ([]proto.Message, error) {
	cfg, err := ParseProxyConfig(cfgSnap.TerminatingGateway.ServiceConfigs[svc].ProxyConfig)
	if err != nil {
		// Do not fail on a config typo. Only log a warning. When there is an error,
		// the parse function returns the default config, so the code can continue.
		s.Logger.Warn(
			"failed to parse Proxy.Config",
			"service", svc.String(),
			"error", err,
		)
	}
	if !structs.IsProtocolHTTPLike(cfg.Protocol) {
		// Only HTTP services can have routes.
		return nil, nil
	}
	routes, err := s.makeRoutes(cfgSnap, svc, clusterName, autoHostRewrite)
	if err != nil {
		return nil, err
	}
	if terminatingGatewayRemovesXFCC(cfgSnap, svc) {
		removeXFCCFromRoutes(routes)
	}
	return routes, nil
}

func (s *ResourceGenerator) makeRoutes(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	clusterName string,
	autoHostRewrite bool,
) ([]proto.Message, error) {
	resolver, hasResolver := cfgSnap.TerminatingGateway.ServiceResolvers[svc]

	if !hasResolver {
		// Use a zero value resolver with no timeout and no subsets
		resolver = &structs.ServiceResolverConfigEntry{}
	}

	var resources []proto.Message
	var lb *structs.LoadBalancer
	if resolver.LoadBalancer != nil {
		lb = resolver.LoadBalancer
	}
	route, err := makeNamedDefaultRouteWithLB(clusterName, lb, resolver.RequestTimeout, autoHostRewrite)
	if err != nil {
		s.Logger.Error("failed to make route", "cluster", clusterName, "error", err)
		return nil, err
	}
	resources = append(resources, route)

	// If there is a service-resolver for this service then also setup routes for each subset
	for name := range resolver.Subsets {
		clusterName = connect.ServiceSNI(svc.Name, name, svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)
		route, err := makeNamedDefaultRouteWithLB(clusterName, lb, resolver.RequestTimeout, true)
		if err != nil {
			s.Logger.Error("failed to make route", "cluster", clusterName, "error", err)
			return nil, err
		}
		resources = append(resources, route)
	}
	return resources, nil
}

func (s *ResourceGenerator) routesForMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	var resources []proto.Message
	for _, svc := range cfgSnap.MeshGatewayValidExportedServices() {
		chain := cfgSnap.MeshGateway.DiscoveryChain[svc]

		if !structs.IsProtocolHTTPLike(chain.Protocol) {
			continue // ignore; not relevant
		}

		if cfgSnap.MeshGateway.Leaf == nil {
			continue // ignore; not ready
		}

		uid := proxycfg.NewUpstreamIDFromServiceName(svc)

		virtualHost, err := s.makeUpstreamRouteForDiscoveryChain(
			cfgSnap,
			uid,
			chain,
			[]string{"*"},
			true,
		)
		if err != nil {
			return nil, err
		}

		route := newRouteConfiguration(uid.EnvoyID())
		route.VirtualHosts = []*envoy_route_v3.VirtualHost{virtualHost}
		resources = append(resources, route)
	}

	return resources, nil
}

func makeNamedDefaultRouteWithLB(clusterName string, lb *structs.LoadBalancer, timeout time.Duration, autoHostRewrite bool) (*envoy_route_v3.RouteConfiguration, error) {
	action := makeRouteActionFromName(clusterName)

	if err := injectLBToRouteAction(lb, action.Route); err != nil {
		return nil, fmt.Errorf("failed to apply load balancer configuration to route action: %w", err)
	}

	// Configure Envoy to rewrite Host header
	if autoHostRewrite {
		action.Route.HostRewriteSpecifier = &envoy_route_v3.RouteAction_AutoHostRewrite{
			AutoHostRewrite: makeBoolValue(true),
		}
	}

	if timeout != 0 {
		action.Route.Timeout = durationpb.New(timeout)
	}

	route := newRouteConfiguration(clusterName)
	route.VirtualHosts = []*envoy_route_v3.VirtualHost{
		{
			Name:    clusterName,
			Domains: []string{"*"},
			Routes: []*envoy_route_v3.Route{
				{
					Match:  makeDefaultRouteMatch(),
					Action: action,
				},
			},
		},
	}
	return route, nil
}

func makeNamedAddressesRoute(routeName string, addresses map[string]string) *envoy_route_v3.RouteConfiguration {
	route := newRouteConfiguration(routeName)
	for clusterName, address := range addresses {
		action := makeRouteActionFromName(clusterName)
		virtualHost := &envoy_route_v3.VirtualHost{
			Name:    clusterName,
			Domains: []string{address},
			Routes: []*envoy_route_v3.Route{
				{
					Match:  makeDefaultRouteMatch(),
					Action: action,
				},
			},
		}
		route.VirtualHosts = append(route.VirtualHosts, virtualHost)
	}

	// sort virtual hosts to have a stable order
	sort.SliceStable(route.VirtualHosts, func(i, j int) bool {
		return route.VirtualHosts[i].Name > route.VirtualHosts[j].Name
	})
	return route
}

// routesForIngressGateway returns the xDS API form of the "routes" of the
// snapshot of an ingress gateway.
func (s *ResourceGenerator) routesForIngressGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var result []proto.Message
	for listenerKey, upstreams := range cfgSnap.IngressGateway.Upstreams {
		// Do not create any route configuration for TCP listeners
		if listenerKey.Protocol == protocolTCP {
			continue
		}
		routes, err := s.ingressListenerRoutes(cfgSnap, listenerKey, upstreams)
		if err != nil {
			return nil, err
		}
		result = append(result, routes...)
	}

	return result, nil
}

// ingressListenerRoutes returns the routes of one HTTP listener of an ingress
// gateway.
func (s *ResourceGenerator) ingressListenerRoutes(
	cfgSnap *proxycfg.ConfigSnapshot,
	listenerKey proxycfg.IngressListenerKey,
	upstreams []structs.Upstream,
) ([]proto.Message, error) {
	var result []proto.Message

	// The TLS config of an upstream sets if it uses the default route or its own
	// routes. The default route gets the upstreams that do not have custom filter
	// chains and routes.
	defaultRoute := newRouteConfiguration(listenerKey.RouteName())

	for i := range upstreams {
		u := &upstreams[i]
		uid := proxycfg.NewUpstreamID(u)
		chain := cfgSnap.IngressGateway.DiscoveryChain[uid]
		if chain == nil {
			continue
		}

		domains := generateUpstreamIngressDomains(listenerKey, u)
		virtualHost, err := s.makeUpstreamRouteForDiscoveryChain(cfgSnap, uid, chain, domains, false)
		if err != nil {
			return nil, err
		}

		// Lookup listener and service config details from ingress gateway
		// definition.
		lCfg, ok := cfgSnap.IngressGateway.Listeners[listenerKey]
		if !ok {
			return nil, fmt.Errorf("missing ingress listener config (service %q listener on proto/port %s/%d)",
				u.DestinationID(), listenerKey.Protocol, listenerKey.Port)
		}
		svc := findIngressServiceMatchingUpstream(lCfg, u)
		if svc == nil {
			return nil, fmt.Errorf("missing service in listener config (service %q listener on proto/port %s/%d)",
				u.DestinationID(), listenerKey.Protocol, listenerKey.Port)
		}

		injectHeaderManipToVirtualHost(svc, virtualHost)

		// See if this upstream has its own route/filter chain
		svcRouteName := routeNameForUpstream(lCfg, *svc)

		// If the routeName is the same as the default one, merge the virtual host
		// to the default route
		if svcRouteName == defaultRoute.Name {
			defaultRoute.VirtualHosts = append(defaultRoute.VirtualHosts, virtualHost)
			continue
		}
		svcRoute := newRouteConfiguration(svcRouteName)
		svcRoute.VirtualHosts = []*envoy_route_v3.VirtualHost{virtualHost}
		result = append(result, svcRoute)
	}

	if len(defaultRoute.VirtualHosts) > 0 {
		result = append(result, defaultRoute)
	}
	return result, nil
}

// routesForAPIGateway returns the xDS API form of the "routes" of the snapshot of an API gateway.
func (s *ResourceGenerator) routesForAPIGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var result []proto.Message

	// Build up the routes in a deterministic way
	readyListeners := getReadyListeners(cfgSnap)
	listenerNames := slices.Sorted(maps.Keys(readyListeners))

	for _, listenerName := range listenerNames {
		readyListener, ok := readyListeners[listenerName]
		if !ok {
			continue
		}

		// Do not create any route configuration for TCP listeners
		if readyListener.listenerCfg.Protocol != structs.ListenerProtocolHTTP {
			continue
		}

		listenerRoute, err := s.apiGatewayListenerRoute(cfgSnap, readyListener)
		if err != nil {
			return nil, err
		}
		if len(listenerRoute.VirtualHosts) > 0 {
			result = append(result, listenerRoute)
		}
	}

	return result, nil
}

// apiGatewayListenerRoute returns the route configuration of one HTTP
// listener of an API gateway.
func (s *ResourceGenerator) apiGatewayListenerRoute(
	cfgSnap *proxycfg.ConfigSnapshot,
	readyListener *readyListener,
) (*envoy_route_v3.RouteConfiguration, error) {
	listenerRoute := newRouteConfiguration(readyListener.listenerKey.RouteName())

	// Combine all the routes of this listener into the smallest set, by the host names that they match.
	allRoutesForListener := make([]*structs.HTTPRouteConfigEntry, 0, len(readyListener.routeReferences))
	for routeRef := range readyListener.routeReferences {
		route, ok := cfgSnap.APIGateway.HTTPRoutes.Get(routeRef)
		if !ok {
			return nil, fmt.Errorf("missing route for route routeRef %s:%s", routeRef.Name, routeRef.Kind)
		}
		allRoutesForListener = append(allRoutesForListener, route)
	}
	consolidatedRoutes := discoverychain.ConsolidateHTTPRoutes(cfgSnap.APIGateway.GatewayConfig, &readyListener.listenerCfg, allRoutesForListener...)

	// Make one virtual host for each host name. When a set of gateway and HTTP routes
	// has no host name, the virtual host is "*".
	for i := range consolidatedRoutes {
		consolidatedRoute := &consolidatedRoutes[i]
		upstream := buildHTTPRouteUpstream(consolidatedRoute, &readyListener.listenerCfg)
		uid := proxycfg.NewUpstreamID(&upstream)
		chain := cfgSnap.APIGateway.DiscoveryChain[uid]
		if chain == nil {
			s.Logger.Debug("Discovery chain not found for flattened route", "discovery chain ID", uid)
			continue
		}

		domains := generateUpstreamAPIsDomains(readyListener.listenerKey, &upstream, consolidatedRoute.Hostnames)
		virtualHost, err := s.makeUpstreamRouteForDiscoveryChain(cfgSnap, uid, chain, domains, false)
		if err != nil {
			return nil, err
		}

		listenerRoute.VirtualHosts = append(listenerRoute.VirtualHosts, virtualHost)
	}

	// Build up the virtual hosts in a deterministic way
	slices.SortStableFunc(listenerRoute.VirtualHosts, func(a, b *envoy_route_v3.VirtualHost) int { return strings.Compare(a.Name, b.Name) })
	return listenerRoute, nil
}

func buildHTTPRouteUpstream(route *structs.HTTPRouteConfigEntry, listener *structs.APIGatewayListener) structs.Upstream {
	return structs.Upstream{
		DestinationName:      route.GetName(),
		DestinationNamespace: route.NamespaceOrDefault(),
		DestinationPartition: route.PartitionOrDefault(),
		IngressHosts:         route.Hostnames,
		LocalBindPort:        listener.Port,
		Config: map[string]interface{}{
			"protocol": string(listener.Protocol),
		},
	}
}

func makeHeadersValueOptions(vals map[string]string, add bool) []*envoy_core_v3.HeaderValueOption {
	opts := make([]*envoy_core_v3.HeaderValueOption, 0, len(vals))
	for k, v := range vals {
		o := &envoy_core_v3.HeaderValueOption{
			Header: &envoy_core_v3.HeaderValue{
				Key:   k,
				Value: v,
			},
			//nolint:staticcheck // SA1019: AppendAction changes the golden files and needs a newer Envoy.
			Append: makeBoolValue(add),
		}
		opts = append(opts, o)
	}
	return opts
}

func findIngressServiceMatchingUpstream(l structs.IngressListener, u *structs.Upstream) *structs.IngressService {
	// Find the service that matches. The validation now makes sure that each unique
	// name has only one IngressService. Older versions did not do this check.
	// This code thinks that there is only one.
	wantSID := u.DestinationID().ServiceName.ToServiceID()
	var foundSameNSWildcard *structs.IngressService
	for i := range l.Services {
		svc := &l.Services[i]
		sid := structs.NewServiceID(svc.Name, &svc.EnterpriseMeta)
		if wantSID.Matches(sid) {
			return svc
		}
		if svc.Name == structs.WildcardSpecifier &&
			svc.NamespaceOrDefault() == wantSID.NamespaceOrDefault() &&
			svc.PartitionOrDefault() == wantSID.PartitionOrDefault() {
			foundSameNSWildcard = svc
		}
	}
	// Didn't find an exact match. Return the wildcard from same service if we
	// found one.
	return foundSameNSWildcard
}

func generateUpstreamIngressDomains(listenerKey proxycfg.IngressListenerKey, u *structs.Upstream) []string {
	var domains []string
	domainsSet := make(map[string]bool)

	namespace := u.GetEnterpriseMeta().NamespaceOrDefault()
	switch {
	case len(u.IngressHosts) > 0:
		// If a user has specified hosts, do not add the default
		// "<service-name>.ingress.*" prefixes
		// Copy the hosts: the appends below must not change the upstream.
		domains = slices.Clone(u.IngressHosts)
	case namespace != structs.IntentionDefaultNamespace:
		domains = []string{fmt.Sprintf("%s.ingress.%s.*", u.DestinationName, namespace)}
	default:
		domains = []string{fmt.Sprintf("%s.ingress.*", u.DestinationName)}
	}

	for _, h := range domains {
		domainsSet[h] = true
	}

	// Host headers can contain port numbers. So match the host with and without
	// the port number. Host headers do not show the well-known ports (HTTP and
	// HTTPS), but they show other ports.
	for _, h := range domains {
		_, _, err := net.SplitHostPort(h)
		// The error message comes from net/ipsock.go of Go.
		// Continue when the address has a port. Ignore other errors from
		// SplitHostPort: the validation of the Host values occurred before, so
		// the input of the user is correct.
		if err == nil || !strings.Contains(err.Error(), "missing port in address") {
			continue
		}

		domainWithPort := fmt.Sprintf("%s:%d", h, listenerKey.Port)

		// Do not add a duplicate domain if a hostname with port is already in the
		// set
		if !domainsSet[domainWithPort] {
			domains = append(domains, domainWithPort)
		}
	}

	return domains
}

func generateUpstreamAPIsDomains(listenerKey proxycfg.APIGatewayListenerKey, u *structs.Upstream, hosts []string) []string {
	withHosts := *u
	withHosts.IngressHosts = hosts
	return generateUpstreamIngressDomains(listenerKey, &withHosts)
}

func (s *ResourceGenerator) makeUpstreamRouteForDiscoveryChain(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid proxycfg.UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	serviceDomains []string,
	forMeshGateway bool,
) (*envoy_route_v3.VirtualHost, error) {
	startNode := chain.Nodes[chain.StartNode]
	if startNode == nil {
		return nil, fmt.Errorf("missing first node in compiled discovery chain for: %s", chain.ServiceName)
	}

	upstreamsSnapshot, err := cfgSnap.ToConfigSnapshotUpstreams()
	if err != nil && !forMeshGateway {
		return nil, err
	}

	in := &chainRouteInput{upstreamsSnapshot: upstreamsSnapshot, chain: chain, forMeshGateway: forMeshGateway}
	var routes []*envoy_route_v3.Route
	switch startNode.Type {
	case structs.DiscoveryGraphNodeTypeRouter:
		routes, err = s.makeRouterRoutes(in, startNode)
	case structs.DiscoveryGraphNodeTypeSplitter:
		routes, err = s.makeSplitterDefaultRoutes(in, startNode)
	case structs.DiscoveryGraphNodeTypeResolver:
		routes, err = s.makeResolverDefaultRoutes(in, startNode)
	default:
		return nil, fmt.Errorf("unknown first node in discovery chain of type: %s", startNode.Type)
	}
	if err != nil {
		return nil, err
	}

	host := &envoy_route_v3.VirtualHost{
		Name:    uid.EnvoyID(),
		Domains: serviceDomains,
		Routes:  routes,
	}

	return host, nil
}

// chainRouteInput is the input of the routes of one discovery chain.
type chainRouteInput struct {
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams
	chain             *structs.CompiledDiscoveryChain
	forMeshGateway    bool
}

// makeRouterRoutes returns the routes of a router node.
func (s *ResourceGenerator) makeRouterRoutes(in *chainRouteInput, startNode *structs.DiscoveryGraphNode) ([]*envoy_route_v3.Route, error) {
	routes := make([]*envoy_route_v3.Route, 0, len(startNode.Routes))
	for _, discoveryRoute := range startNode.Routes {
		route, err := s.makeRouterRoute(in, discoveryRoute)
		if err != nil {
			return nil, err
		}
		if route != nil {
			routes = append(routes, route)
		}
	}
	return routes, nil
}

// makeRouterRoute returns the route of one route of a router node. It
// returns nil and no error when the target has no cluster.
func (s *ResourceGenerator) makeRouterRoute(in *chainRouteInput, discoveryRoute *structs.DiscoveryRoute) (*envoy_route_v3.Route, error) {
	routeMatch := makeRouteMatchForDiscoveryRoute(discoveryRoute)

	var routeAction *envoy_route_v3.Route_Route
	nextNode := in.chain.Nodes[discoveryRoute.NextNode]
	switch nextNode.Type {
	case structs.DiscoveryGraphNodeTypeSplitter:
		ra, err := s.makeRouteActionForSplitter(in.upstreamsSnapshot, nextNode.Splits, in.chain, in.forMeshGateway)
		if err != nil {
			return nil, err
		}
		routeAction = ra

	case structs.DiscoveryGraphNodeTypeResolver:
		ra, ok := s.makeRouteActionForChainCluster(in.upstreamsSnapshot, nextNode.Resolver.Target, in.chain, in.forMeshGateway)
		if !ok {
			return nil, nil //nolint:nilnil // No cluster is not an error.
		}
		routeAction = ra

	default:
		return nil, fmt.Errorf("unexpected graph node after route %q", nextNode.Type)
	}

	if err := injectLBToRouteAction(nextNode.LoadBalancer, routeAction.Route); err != nil {
		return nil, fmt.Errorf("failed to apply load balancer configuration to route action: %w", err)
	}

	// TODO(rb): Better help handle the envoy case where you need (prefix=/foo/,rewrite=/) and (exact=/foo,rewrite=/) to do a full rewrite

	route := &envoy_route_v3.Route{}
	if destination := discoveryRoute.Definition.Destination; destination != nil {
		applyRouteDestination(destination, routeAction, routeMatch, route)
	}

	route.Match = routeMatch
	route.Action = routeAction
	return route, nil
}

// applyRouteDestination applies the destination of a discovery route to the
// route action, the route match and the route.
func applyRouteDestination(
	destination *structs.ServiceRouteDestination,
	routeAction *envoy_route_v3.Route_Route,
	routeMatch *envoy_route_v3.RouteMatch,
	route *envoy_route_v3.Route,
) {
	if destination.PrefixRewrite != "" {
		applyPrefixRewrite(routeAction.Route, routeMatch, destination.PrefixRewrite)
	}

	if destination.RequestTimeout > 0 {
		routeAction.Route.Timeout = durationpb.New(destination.RequestTimeout)
	}

	if destination.IdleTimeout > 0 {
		routeAction.Route.IdleTimeout = durationpb.New(destination.IdleTimeout)
	}

	if destination.HasRetryFeatures() {
		routeAction.Route.RetryPolicy = getRetryPolicyForDestination(destination)
	}

	injectHeaderManipToRoute(destination, route)
}

// makeSplitterDefaultRoutes returns the default route of a splitter start
// node.
func (s *ResourceGenerator) makeSplitterDefaultRoutes(in *chainRouteInput, startNode *structs.DiscoveryGraphNode) ([]*envoy_route_v3.Route, error) {
	routeAction, err := s.makeRouteActionForSplitter(in.upstreamsSnapshot, startNode.Splits, in.chain, in.forMeshGateway)
	if err != nil {
		return nil, err
	}
	if err := injectLBToRouteAction(startNode.LoadBalancer, routeAction.Route); err != nil {
		return nil, fmt.Errorf("failed to apply load balancer configuration to route action: %w", err)
	}

	defaultRoute := &envoy_route_v3.Route{
		Match:  makeDefaultRouteMatch(),
		Action: routeAction,
	}
	return []*envoy_route_v3.Route{defaultRoute}, nil
}

// makeResolverDefaultRoutes returns the default route of a resolver start
// node. It returns no routes when the target has no cluster.
func (s *ResourceGenerator) makeResolverDefaultRoutes(in *chainRouteInput, startNode *structs.DiscoveryGraphNode) ([]*envoy_route_v3.Route, error) {
	routeAction, ok := s.makeRouteActionForChainCluster(in.upstreamsSnapshot, startNode.Resolver.Target, in.chain, in.forMeshGateway)
	if !ok {
		return nil, nil
	}
	if err := injectLBToRouteAction(startNode.LoadBalancer, routeAction.Route); err != nil {
		return nil, fmt.Errorf("failed to apply load balancer configuration to route action: %w", err)
	}

	if startNode.Resolver.RequestTimeout > 0 {
		routeAction.Route.Timeout = durationpb.New(startNode.Resolver.RequestTimeout)
	}
	defaultRoute := &envoy_route_v3.Route{
		Match:  makeDefaultRouteMatch(),
		Action: routeAction,
	}
	return []*envoy_route_v3.Route{defaultRoute}, nil
}

func getRetryPolicyForDestination(destination *structs.ServiceRouteDestination) *envoy_route_v3.RetryPolicy {
	retryPolicy := &envoy_route_v3.RetryPolicy{}
	if destination.NumRetries > 0 {
		retryPolicy.NumRetries = makeUint32Value(int(destination.NumRetries))
	}

	// The RetryOn magic values come from: https://www.envoyproxy.io/docs/envoy/v1.10.0/configuration/http_filters/router_filter#config-http-filters-router-x-envoy-retry-on
	var retryStrings []string

	if len(destination.RetryOn) > 0 {
		retryStrings = append(retryStrings, destination.RetryOn...)
	}

	if destination.RetryOnConnectFailure {
		// To enable connect-failure, add it to the RetryOn list or use the old RetryOnConnectFailure option.
		// Make sure that it is not in the RetryOn list. So it does not occur two times.
		connectFailureExists := false
		for _, r := range retryStrings {
			if r == "connect-failure" {
				connectFailureExists = true
			}
		}
		if !connectFailureExists {
			retryStrings = append(retryStrings, "connect-failure")
		}
	}

	if len(destination.RetryOnStatusCodes) > 0 {
		retryStrings = append(retryStrings, "retriable-status-codes")
		retryPolicy.RetriableStatusCodes = destination.RetryOnStatusCodes
	}

	retryPolicy.RetryOn = strings.Join(retryStrings, ",")

	return retryPolicy
}

func makeRouteMatchForDiscoveryRoute(discoveryRoute *structs.DiscoveryRoute) *envoy_route_v3.RouteMatch {
	match := discoveryRoute.Definition.Match
	if match == nil || match.IsEmpty() {
		return makeDefaultRouteMatch()
	}

	em := &envoy_route_v3.RouteMatch{}
	setRoutePathSpecifier(em, match.HTTP)

	if len(match.HTTP.Header) > 0 {
		em.Headers = make([]*envoy_route_v3.HeaderMatcher, 0, len(match.HTTP.Header))
		for i := range match.HTTP.Header {
			if eh := makeRouteHeaderMatcher(&match.HTTP.Header[i]); eh != nil {
				em.Headers = append(em.Headers, eh)
			}
		}
	}

	if len(match.HTTP.Methods) > 0 {
		methodHeaderRegex := strings.Join(match.HTTP.Methods, "|")

		eh := &envoy_route_v3.HeaderMatcher{
			Name: ":method",
			//nolint:staticcheck // SA1019: StringMatch changes the golden files.
			HeaderMatchSpecifier: &envoy_route_v3.HeaderMatcher_SafeRegexMatch{
				SafeRegexMatch: makeEnvoyRegexMatch(methodHeaderRegex),
			},
		}

		em.Headers = append(em.Headers, eh)
	}

	if len(match.HTTP.QueryParam) > 0 {
		em.QueryParameters = make([]*envoy_route_v3.QueryParameterMatcher, 0, len(match.HTTP.QueryParam))
		for i := range match.HTTP.QueryParam {
			if eq := makeRouteQueryParamMatcher(&match.HTTP.QueryParam[i]); eq != nil {
				em.QueryParameters = append(em.QueryParameters, eq)
			}
		}
	}

	return em
}

// setRoutePathSpecifier sets the path specifier of an HTTP route match.
func setRoutePathSpecifier(em *envoy_route_v3.RouteMatch, match *structs.ServiceRouteHTTPMatch) {
	switch {
	case match.PathExact != "":
		em.PathSpecifier = &envoy_route_v3.RouteMatch_Path{
			Path: match.PathExact,
		}
	case match.PathPrefix != "":
		em.PathSpecifier = &envoy_route_v3.RouteMatch_Prefix{
			Prefix: match.PathPrefix,
		}
	case match.PathRegex != "":
		em.PathSpecifier = &envoy_route_v3.RouteMatch_SafeRegex{
			SafeRegex: makeEnvoyRegexMatch(match.PathRegex),
		}
	default:
		em.PathSpecifier = &envoy_route_v3.RouteMatch_Prefix{
			Prefix: "/",
		}
	}
}

// makeRouteHeaderMatcher returns the Envoy matcher of a header match. It
// returns nil when the match has no condition.
func makeRouteHeaderMatcher(hdr *structs.ServiceRouteHTTPMatchHeader) *envoy_route_v3.HeaderMatcher {
	eh := &envoy_route_v3.HeaderMatcher{
		Name:        hdr.Name,
		InvertMatch: hdr.Invert,
	}

	//nolint:staticcheck // SA1019: StringMatch changes the golden files.
	switch {
	case hdr.Exact != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_ExactMatch{
			ExactMatch: hdr.Exact,
		}
	case hdr.Regex != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_SafeRegexMatch{
			SafeRegexMatch: makeEnvoyRegexMatch(hdr.Regex),
		}
	case hdr.Prefix != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_PrefixMatch{
			PrefixMatch: hdr.Prefix,
		}
	case hdr.Suffix != "":
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_SuffixMatch{
			SuffixMatch: hdr.Suffix,
		}
	case hdr.Present:
		eh.HeaderMatchSpecifier = &envoy_route_v3.HeaderMatcher_PresentMatch{
			PresentMatch: true,
		}
	default:
		return nil // This cannot occur. Skip it.
	}
	return eh
}

// makeRouteQueryParamMatcher returns the Envoy matcher of a query parameter
// match. It returns nil when the match has no condition.
func makeRouteQueryParamMatcher(qm *structs.ServiceRouteHTTPMatchQueryParam) *envoy_route_v3.QueryParameterMatcher {
	eq := &envoy_route_v3.QueryParameterMatcher{
		Name: qm.Name,
	}

	switch {
	case qm.Exact != "":
		eq.QueryParameterMatchSpecifier = &envoy_route_v3.QueryParameterMatcher_StringMatch{
			StringMatch: &envoy_matcher_v3.StringMatcher{
				MatchPattern: &envoy_matcher_v3.StringMatcher_Exact{
					Exact: qm.Exact,
				},
			},
		}
	case qm.Regex != "":
		eq.QueryParameterMatchSpecifier = &envoy_route_v3.QueryParameterMatcher_StringMatch{
			StringMatch: &envoy_matcher_v3.StringMatcher{
				MatchPattern: &envoy_matcher_v3.StringMatcher_SafeRegex{
					SafeRegex: makeEnvoyRegexMatch(qm.Regex),
				},
			},
		}
	case qm.Present:
		eq.QueryParameterMatchSpecifier = &envoy_route_v3.QueryParameterMatcher_PresentMatch{
			PresentMatch: true,
		}
	default:
		return nil // This cannot occur. Skip it.
	}
	return eq
}

func makeDefaultRouteMatch() *envoy_route_v3.RouteMatch {
	return &envoy_route_v3.RouteMatch{
		PathSpecifier: &envoy_route_v3.RouteMatch_Prefix{
			Prefix: "/",
		},
		// TODO(banks): Envoy can match only valid gRPC requests. This can be
		// useful for gRPC services, but the current Envoy SDK version does not
		// have it. The docs say that Envoy 1.8.0 has it. Do this after an update
		// of the dependencies.
	}
}

func (s *ResourceGenerator) makeRouteActionForChainCluster(
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams,
	targetID string,
	chain *structs.CompiledDiscoveryChain,
	forMeshGateway bool,
) (*envoy_route_v3.Route_Route, bool) {
	clusterName := s.getTargetClusterName(upstreamsSnapshot, chain, targetID, forMeshGateway, false)
	if clusterName == "" {
		return nil, false
	}
	return makeRouteActionFromName(clusterName), true
}

func makeRouteActionFromName(clusterName string) *envoy_route_v3.Route_Route {
	return &envoy_route_v3.Route_Route{
		Route: &envoy_route_v3.RouteAction{
			ClusterSpecifier: &envoy_route_v3.RouteAction_Cluster{
				Cluster: clusterName,
			},
		},
	}
}

func (s *ResourceGenerator) makeRouteActionForSplitter(
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams,
	splits []*structs.DiscoverySplit,
	chain *structs.CompiledDiscoveryChain,
	forMeshGateway bool,
) (*envoy_route_v3.Route_Route, error) {
	clusters := make([]*envoy_route_v3.WeightedCluster_ClusterWeight, 0, len(splits))
	totalWeight := 0
	for _, split := range splits {
		nextNode := chain.Nodes[split.NextNode]

		if nextNode.Type != structs.DiscoveryGraphNodeTypeResolver {
			return nil, fmt.Errorf("unexpected splitter destination node type: %s", nextNode.Type)
		}
		targetID := nextNode.Resolver.Target

		clusterName := s.getTargetClusterName(upstreamsSnapshot, chain, targetID, forMeshGateway, false)
		if clusterName == "" {
			continue
		}

		// The smallest representable weight is 1/10000 or .01% but envoy
		// deals with integers so scale everything up by 100x.
		weight := int(split.Weight * 100)
		totalWeight += weight
		cw := &envoy_route_v3.WeightedCluster_ClusterWeight{
			Weight: makeUint32Value(weight),
			Name:   clusterName,
		}
		injectHeaderManipToWeightedCluster(split.Definition, cw)

		clusters = append(clusters, cw)
	}

	if len(clusters) == 0 {
		return nil, fmt.Errorf("number of clusters in splitter must be > 0; got %d", len(clusters))
	}

	if err := balanceSplitWeights(clusters, totalWeight); err != nil {
		return nil, err
	}

	return &envoy_route_v3.Route_Route{
		Route: &envoy_route_v3.RouteAction{
			ClusterSpecifier: &envoy_route_v3.RouteAction_WeightedClusters{
				WeightedClusters: &envoy_route_v3.WeightedCluster{
					Clusters: clusters,
					//nolint:staticcheck // SA1019: Envoy 1.x still reads it. A removal changes the golden files.
					TotalWeight: makeUint32Value(envoyWeightScale), // scaled up 100%
				},
			},
		},
	}, nil
}

// envoyWeightScale is the sum of the weights of the clusters of a split. Envoy
// uses integers, so the weights are percentages scaled up 100 times.
const envoyWeightScale = 10000

// balanceSplitWeights changes the weight of the first cluster, so that the sum
// of the weights is envoyWeightScale. Before, the code added the excess when
// the sum was too large, so Envoy got a sum that was not envoyWeightScale.
func balanceSplitWeights(clusters []*envoy_route_v3.WeightedCluster_ClusterWeight, totalWeight int) error {
	first := int(clusters[0].GetWeight().GetValue()) + envoyWeightScale - totalWeight
	if first < 0 {
		return fmt.Errorf("split weights add up to %d, more than %d", totalWeight, envoyWeightScale)
	}
	clusters[0].Weight = makeUint32Value(first)
	return nil
}

func injectLBToRouteAction(lb *structs.LoadBalancer, action *envoy_route_v3.RouteAction) error {
	if lb == nil || !lb.IsHashBased() {
		return nil
	}

	result := make([]*envoy_route_v3.RouteAction_HashPolicy, 0, len(lb.HashPolicies))
	for i := range lb.HashPolicies {
		hp, err := makeRouteHashPolicy(&lb.HashPolicies[i])
		if err != nil {
			return err
		}
		result = append(result, hp)
	}
	action.HashPolicy = result
	return nil
}

// makeRouteHashPolicy returns the Envoy hash policy of a load balancer hash
// policy.
func makeRouteHashPolicy(policy *structs.HashPolicy) (*envoy_route_v3.RouteAction_HashPolicy, error) {
	hp := &envoy_route_v3.RouteAction_HashPolicy{Terminal: policy.Terminal}
	if policy.SourceIP {
		hp.PolicySpecifier = &envoy_route_v3.RouteAction_HashPolicy_ConnectionProperties_{
			ConnectionProperties: &envoy_route_v3.RouteAction_HashPolicy_ConnectionProperties{
				SourceIp: true,
			},
		}
		return hp, nil
	}

	switch policy.Field {
	case structs.HashPolicyHeader:
		hp.PolicySpecifier = &envoy_route_v3.RouteAction_HashPolicy_Header_{
			Header: &envoy_route_v3.RouteAction_HashPolicy_Header{
				HeaderName: policy.FieldValue,
			},
		}
	case structs.HashPolicyCookie:
		hp.PolicySpecifier = &envoy_route_v3.RouteAction_HashPolicy_Cookie_{
			Cookie: makeRouteHashCookie(policy),
		}
	case structs.HashPolicyQueryParam:
		hp.PolicySpecifier = &envoy_route_v3.RouteAction_HashPolicy_QueryParameter_{
			QueryParameter: &envoy_route_v3.RouteAction_HashPolicy_QueryParameter{
				Name: policy.FieldValue,
			},
		}
	default:
		return nil, fmt.Errorf("unsupported load balancer hash policy field: %v", policy.Field)
	}
	return hp, nil
}

// makeRouteHashCookie returns the cookie of a cookie hash policy.
func makeRouteHashCookie(policy *structs.HashPolicy) *envoy_route_v3.RouteAction_HashPolicy_Cookie {
	cookie := &envoy_route_v3.RouteAction_HashPolicy_Cookie{
		Name: policy.FieldValue,
	}
	if policy.CookieConfig == nil {
		return cookie
	}
	cookie.Path = policy.CookieConfig.Path

	if policy.CookieConfig.TTL != 0 {
		cookie.Ttl = durationpb.New(policy.CookieConfig.TTL)
	}

	// When the TTL is zero, Envoy makes a session cookie.
	if policy.CookieConfig.Session {
		cookie.Ttl = durationpb.New(0)
	}
	return cookie
}

// headerManipFields are the header fields of an Envoy route, virtual host or
// weighted cluster.
type headerManipFields struct {
	requestAdd     *[]*envoy_core_v3.HeaderValueOption
	requestRemove  *[]string
	responseAdd    *[]*envoy_core_v3.HeaderValueOption
	responseRemove *[]string
}

// apply adds the request and response header changes to the fields.
func (f headerManipFields) apply(request, response *structs.HTTPHeaderModifiers) {
	if !request.IsZero() {
		*f.requestAdd = append(*f.requestAdd, makeHeadersValueOptions(request.Add, true)...)
		*f.requestAdd = append(*f.requestAdd, makeHeadersValueOptions(request.Set, false)...)
		*f.requestRemove = append(*f.requestRemove, request.Remove...)
	}
	if !response.IsZero() {
		*f.responseAdd = append(*f.responseAdd, makeHeadersValueOptions(response.Add, true)...)
		*f.responseAdd = append(*f.responseAdd, makeHeadersValueOptions(response.Set, false)...)
		*f.responseRemove = append(*f.responseRemove, response.Remove...)
	}
}

func injectHeaderManipToRoute(dest *structs.ServiceRouteDestination, r *envoy_route_v3.Route) {
	headerManipFields{
		requestAdd: &r.RequestHeadersToAdd, requestRemove: &r.RequestHeadersToRemove,
		responseAdd: &r.ResponseHeadersToAdd, responseRemove: &r.ResponseHeadersToRemove,
	}.apply(dest.RequestHeaders, dest.ResponseHeaders)
}

func injectHeaderManipToVirtualHost(dest *structs.IngressService, vh *envoy_route_v3.VirtualHost) {
	headerManipFields{
		requestAdd: &vh.RequestHeadersToAdd, requestRemove: &vh.RequestHeadersToRemove,
		responseAdd: &vh.ResponseHeadersToAdd, responseRemove: &vh.ResponseHeadersToRemove,
	}.apply(dest.RequestHeaders, dest.ResponseHeaders)
}

func injectHeaderManipToWeightedCluster(split *structs.ServiceSplit, c *envoy_route_v3.WeightedCluster_ClusterWeight) {
	headerManipFields{
		requestAdd: &c.RequestHeadersToAdd, requestRemove: &c.RequestHeadersToRemove,
		responseAdd: &c.ResponseHeadersToAdd, responseRemove: &c.ResponseHeadersToRemove,
	}.apply(split.RequestHeaders, split.ResponseHeaders)
}
