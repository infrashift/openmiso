// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/hashicorp/go-bexpr"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// UnnamedSubset is the name of the default subset of a service.
const UnnamedSubset = ""

// endpointsFromSnapshot returns the xDS API form of the "endpoints" of the snapshot.
func (s *ResourceGenerator) endpointsFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		return s.endpointsFromSnapshotConnectProxy(cfgSnap)
	case structs.ServiceKindTerminatingGateway:
		return s.endpointsFromSnapshotTerminatingGateway(cfgSnap)
	case structs.ServiceKindMeshGateway:
		return s.endpointsFromSnapshotMeshGateway(cfgSnap)
	case structs.ServiceKindIngressGateway:
		return s.endpointsFromSnapshotIngressGateway(cfgSnap)
	case structs.ServiceKindAPIGateway:
		return s.endpointsFromSnapshotAPIGateway(cfgSnap)
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}

// endpointsFromSnapshotConnectProxy returns the xDS API form of the "endpoints"
// (upstream instances) of the snapshot.
func (s *ResourceGenerator) endpointsFromSnapshotConnectProxy(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	// TODO: this estimate is wrong
	resources := make([]proto.Message, 0,
		len(cfgSnap.ConnectProxy.PreparedQueryEndpoints)+
			cfgSnap.ConnectProxy.PeerUpstreamEndpoints.Len()+
			len(cfgSnap.ConnectProxy.WatchedUpstreamEndpoints))

	chainResources, err := s.connectProxyChainEndpoints(cfgSnap)
	if err != nil {
		return nil, err
	}
	resources = append(resources, chainResources...)

	peerResources, err := s.connectProxyPeerEndpoints(cfgSnap)
	if err != nil {
		return nil, err
	}
	resources = append(resources, peerResources...)

	resources = append(resources, connectProxyPreparedQueryEndpoints(cfgSnap)...)
	resources = append(resources, connectProxyDestinationEndpoints(cfgSnap)...)
	return resources, nil
}

// connectProxyChainEndpoints returns the endpoints of the discovery chains of
// a connect proxy.
func (s *ResourceGenerator) connectProxyChainEndpoints(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message
	// NOTE: When this loop skips a chain, clusters.go MUST also skip that discovery
	// chain. So the set of endpoints agrees with the set of clusters.
	for uid, chain := range cfgSnap.ConnectProxy.DiscoveryChain {
		upstream, skip := cfgSnap.ConnectProxy.GetUpstream(&uid, &cfgSnap.ProxyID.EnterpriseMeta)
		if skip {
			// Skip the discovery chain. It has no known explicit or implicit upstream.
			continue
		}

		var upstreamConfigMap map[string]interface{}
		if upstream != nil {
			upstreamConfigMap = upstream.Config
		}

		es, err := s.endpointsFromDiscoveryChain(
			&uid,
			chain,
			cfgSnap,
			cfgSnap.Locality,
			upstreamConfigMap,
			cfgSnap.ConnectProxy.WatchedUpstreamEndpoints[uid],
			cfgSnap.ConnectProxy.WatchedGatewayEndpoints[uid],
			false,
		)
		if err != nil {
			return nil, err
		}
		resources = append(resources, es...)
	}
	return resources, nil
}

// connectProxyPeerEndpoints returns the endpoints of the peered upstreams of
// a connect proxy.
func (s *ResourceGenerator) connectProxyPeerEndpoints(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message
	// NOTE: When this loop skips an upstream, clusters.go MUST also skip that
	// upstream. So the set of endpoints agrees with the set of clusters.
	for _, uid := range cfgSnap.ConnectProxy.PeeredUpstreamIDs() {
		upstream, skip := cfgSnap.ConnectProxy.GetUpstream(&uid, &cfgSnap.ProxyID.EnterpriseMeta)
		if skip {
			// Skip the discovery chain. It has no known explicit or implicit upstream.
			continue
		}

		tbs, ok := cfgSnap.ConnectProxy.UpstreamPeerTrustBundles.Get(uid.Peer)
		if !ok {
			// This cannot occur: the loop reads only the upstreams that have a
			// trust bundle.
			return nil, fmt.Errorf("trust bundle not ready for peer %s", uid.Peer)
		}

		clusterName := generatePeeredClusterName(&uid, tbs)

		mgwMode := structs.MeshGatewayModeDefault
		if upstream != nil {
			mgwMode = upstream.MeshGateway.Mode
		}
		loadAssignment, err := s.makeUpstreamLoadAssignmentForPeerService(cfgSnap, clusterName, &uid, mgwMode)
		if err != nil {
			return nil, err
		}

		if loadAssignment != nil {
			resources = append(resources, loadAssignment)
		}
	}
	return resources, nil
}

// connectProxyPreparedQueryEndpoints returns the endpoints of the prepared
// query upstreams of a connect proxy.
func connectProxyPreparedQueryEndpoints(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var resources []proto.Message
	// Only prepared queries need this loop on the explicit upstreams. They have no discovery chains.
	for i := range cfgSnap.Proxy.Upstreams {
		u := &cfgSnap.Proxy.Upstreams[i]
		if u.DestinationType != structs.UpstreamDestTypePreparedQuery {
			continue
		}
		uid := proxycfg.NewUpstreamID(u)

		endpoints, ok := cfgSnap.ConnectProxy.PreparedQueryEndpoints[uid]
		if !ok {
			continue
		}

		dc := u.Datacenter
		if dc == "" {
			dc = cfgSnap.Datacenter
		}
		clusterName := connect.UpstreamSNI(u, "", dc, cfgSnap.Roots.TrustDomain)
		la := makeLoadAssignment(
			clusterName,
			[]loadAssignmentEndpointGroup{
				{Endpoints: endpoints},
			},
			cfgSnap.Locality,
		)
		resources = append(resources, la)
	}
	return resources
}

// connectProxyDestinationEndpoints returns the gateway endpoints of the
// possible destinations in the mesh.
func connectProxyDestinationEndpoints(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var resources []proto.Message
	cfgSnap.ConnectProxy.DestinationsUpstream.ForEachKey(func(uid proxycfg.UpstreamID) bool {
		svcConfig, ok := cfgSnap.ConnectProxy.DestinationsUpstream.Get(uid)
		if !ok || svcConfig.Destination == nil {
			return true
		}

		endpoints, ok := cfgSnap.ConnectProxy.DestinationGateways.Get(uid)
		if !ok {
			return true
		}

		for _, address := range svcConfig.Destination.Addresses {
			name := clusterNameForDestination(cfgSnap, uid.Name, address, uid.NamespaceOrDefault(), uid.PartitionOrDefault())
			la := makeLoadAssignment(
				name,
				[]loadAssignmentEndpointGroup{
					{Endpoints: endpoints},
				},
				proxycfg.GatewayKey{ /*empty so it never matches*/ },
			)
			resources = append(resources, la)
		}

		return true
	})
	return resources
}

func (s *ResourceGenerator) filterSubsetEndpoints(subset *structs.ServiceResolverSubset, endpoints structs.CheckServiceNodes) (structs.CheckServiceNodes, error) {
	// locally execute the subsets filter
	if subset.Filter != "" {
		filter, err := bexpr.CreateFilter(subset.Filter, nil, endpoints)
		if err != nil {
			return nil, err
		}

		raw, err := filter.Execute(endpoints)
		if err != nil {
			return nil, err
		}
		nodes, ok := raw.(structs.CheckServiceNodes)
		if !ok {
			return nil, fmt.Errorf("subset filter returned %T, not CheckServiceNodes", raw)
		}
		return nodes, nil
	}
	return endpoints, nil
}

func (s *ResourceGenerator) endpointsFromSnapshotTerminatingGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	return s.endpointsFromServicesAndResolvers(cfgSnap, cfgSnap.TerminatingGateway.ServiceGroups, cfgSnap.TerminatingGateway.ServiceResolvers)
}

func (s *ResourceGenerator) endpointsFromSnapshotMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	keys := cfgSnap.MeshGateway.GatewayKeys()

	// The count to allocate. This is the minimum. The code also adds the clusters of each subset.
	// 1 cluster for each remote datacenter or partition
	// 1 cluster for each local service
	// 1 cluster for each unique peer server (control plane traffic)
	resources := make([]proto.Message, 0, len(keys)+len(cfgSnap.MeshGateway.ServiceGroups)+len(cfgSnap.MeshGateway.PeerServers))

	resources = append(resources, s.meshGatewayRemoteEndpoints(cfgSnap, keys)...)

	// Make the endpoints of the local servers when WAN federation is on.
	if meshGatewayWANFederation(cfgSnap) {
		resources = append(resources, meshGatewayWANServerEndpoints(cfgSnap)...)
	}

	// Make the endpoints of the cluster that peers use to connect to the local servers.
	// With peering through gateways, the load balancer sends traffic to all the local servers.
	// A peer cannot address one server.
	if cfg := cfgSnap.MeshConfig(); cfg.PeerThroughMeshGateways() {
		if la := s.meshGatewayPeeringServerEndpoints(cfgSnap); la != nil {
			resources = append(resources, la)
		}
	}

	// Generate the endpoints for each service and its subsets
	e, err := s.endpointsFromServicesAndResolvers(cfgSnap, cfgSnap.MeshGateway.ServiceGroups, cfgSnap.MeshGateway.ServiceResolvers)
	if err != nil {
		return nil, err
	}
	resources = append(resources, e...)

	// Generate the endpoints for exported discovery chain targets.
	e, err = s.makeExportedUpstreamEndpointsForMeshGateway(cfgSnap)
	if err != nil {
		return nil, err
	}
	resources = append(resources, e...)

	// Make the endpoints to the imported peer services.
	e, err = s.makeEndpointsForOutgoingPeeredServices(cfgSnap)
	if err != nil {
		return nil, err
	}
	resources = append(resources, e...)

	// Generate the endpoints for peer server control planes.
	resources = append(resources, makePeerServerEndpointsForMeshGateway(cfgSnap)...)

	return resources, nil
}

// meshGatewayWANFederation tells if the mesh gateway serves the WAN
// federation of the servers.
func meshGatewayWANFederation(cfgSnap *proxycfg.ConfigSnapshot) bool {
	return cfgSnap.ProxyID.InDefaultPartition() &&
		cfgSnap.ServiceMeta[structs.MetaWANFederationKey] == "1" &&
		cfgSnap.ServerSNIFn != nil
}

// meshGatewayLocalServers returns the local Consul servers that the mesh
// gateway watches. It returns nil when the watch has no data yet.
func meshGatewayLocalServers(cfgSnap *proxycfg.ConfigSnapshot) structs.CheckServiceNodes {
	servers, ok := cfgSnap.MeshGateway.WatchedLocalServers.Get(structs.ConsulServiceName)
	if !ok {
		return nil
	}
	return servers
}

// meshGatewayRemoteEndpoints returns the endpoints of the remote datacenters
// and partitions of a mesh gateway.
func (s *ResourceGenerator) meshGatewayRemoteEndpoints(cfgSnap *proxycfg.ConfigSnapshot, keys []proxycfg.GatewayKey) []proto.Message {
	var resources []proto.Message
	wanFederation := meshGatewayWANFederation(cfgSnap)
	for _, key := range keys {
		if key.Matches(cfgSnap.Datacenter, cfgSnap.ProxyID.PartitionOrDefault()) {
			continue // skip local
		}
		// Also skip the gateways that have a host name as their address. EDS cannot
		// resolve host names, so CDS gives them.
		if len(cfgSnap.MeshGateway.HostnameDatacenters[key.String()]) > 0 {
			continue
		}

		endpoints := cfgSnap.GetMeshGatewayEndpoints(key)
		if len(endpoints) == 0 {
			s.Logger.Error("skipping mesh gateway endpoints because no definition found", "datacenter", key)
			continue
		}

		groups := []loadAssignmentEndpointGroup{{Endpoints: endpoints}}

		// standard connect
		clusterName := connect.GatewaySNI(key.Datacenter, key.Partition, cfgSnap.Roots.TrustDomain)
		resources = append(resources, makeLoadAssignment(clusterName, groups, cfgSnap.Locality))

		if wanFederation {
			clusterName := cfgSnap.ServerSNIFn(key.Datacenter, "")
			resources = append(resources, makeLoadAssignment(clusterName, groups, cfgSnap.Locality))
		}
	}
	return resources
}

// meshGatewayWANServerEndpoints returns an endpoint for each local server,
// and one endpoint for all the local servers.
func meshGatewayWANServerEndpoints(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	servers := meshGatewayLocalServers(cfgSnap)
	resources := make([]proto.Message, 0, len(servers)+1)
	allServersLbEndpoints := make([]*envoy_endpoint_v3.LbEndpoint, 0, len(servers))

	for _, srv := range servers {
		clusterName := cfgSnap.ServerSNIFn(cfgSnap.Datacenter, srv.Node.Node)

		_, addr, port := srv.BestAddress(false /*wan*/)

		lbEndpoint := &envoy_endpoint_v3.LbEndpoint{
			HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
				Endpoint: &envoy_endpoint_v3.Endpoint{
					Address: makeAddress(addr, port),
				},
			},
			HealthStatus: envoy_core_v3.HealthStatus_UNKNOWN,
		}

		cla := &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: clusterName,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{{
				LbEndpoints: []*envoy_endpoint_v3.LbEndpoint{lbEndpoint},
			}},
		}
		allServersLbEndpoints = append(allServersLbEndpoints, lbEndpoint)

		resources = append(resources, cla)
	}

	// Add one endpoint for all the servers. So remote datacenters can connect
	// to ANY server in this datacenter without its name.
	resources = append(resources, &envoy_endpoint_v3.ClusterLoadAssignment{
		ClusterName: cfgSnap.ServerSNIFn(cfgSnap.Datacenter, ""),
		Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{{
			LbEndpoints: allServersLbEndpoints,
		}},
	})
	return resources
}

// meshGatewayPeeringServerEndpoints returns the endpoints of the local servers
// for the peering control plane traffic. It returns nil when no server has
// a gRPC TLS port.
func (s *ResourceGenerator) meshGatewayPeeringServerEndpoints(cfgSnap *proxycfg.ConfigSnapshot) *envoy_endpoint_v3.ClusterLoadAssignment {
	var serverEndpoints []*envoy_endpoint_v3.LbEndpoint

	for _, srv := range meshGatewayLocalServers(cfgSnap) {
		if isReplica := srv.Service.Meta["read_replica"]; isReplica == "true" {
			// Only the local leader can process peering control plane traffic. Do not
			// send traffic to read replicas. They are never Raft voters.
			continue
		}

		// semscope: allow(NASA-P10-07) the port comes from the grpc_tls_port meta, not from the address
		_, addr, _ := srv.BestAddress(false)
		portStr, ok := srv.Service.Meta["grpc_tls_port"]
		if !ok {
			s.Logger.Warn("peering is enabled but local server does not have the required gRPC TLS port configured",
				"server", srv.Node.Node)
			continue
		}
		port, err := parsePort(portStr)
		if err != nil {
			s.Logger.Error("peering is enabled but local server has invalid gRPC TLS port",
				"server", srv.Node.Node, "port", portStr, "error", err)
			continue
		}

		serverEndpoints = append(serverEndpoints, &envoy_endpoint_v3.LbEndpoint{
			HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
				Endpoint: &envoy_endpoint_v3.Endpoint{
					Address: makeAddress(addr, port),
				},
			},
		})
	}
	if len(serverEndpoints) == 0 {
		return nil
	}
	return &envoy_endpoint_v3.ClusterLoadAssignment{
		ClusterName: connect.PeeringServerSAN(cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain),
		Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{{
			LbEndpoints: serverEndpoints,
		}},
	}
}

func (s *ResourceGenerator) endpointsFromServicesAndResolvers(
	cfgSnap *proxycfg.ConfigSnapshot,
	services map[structs.ServiceName]structs.CheckServiceNodes,
	resolvers map[structs.ServiceName]*structs.ServiceResolverConfigEntry,
) ([]proto.Message, error) {
	resources := make([]proto.Message, 0, len(services))

	// generate the endpoints for the linked service groups
	for svc, endpoints := range services {
		// Make no endpoints for services that have host names as addresses.
		// EDS cannot resolve host names, so CDS gives them.
		if cfgSnap.Kind == structs.ServiceKindTerminatingGateway && len(cfgSnap.TerminatingGateway.HostnameServices[svc]) > 0 {
			continue
		}

		clusterEndpoints, err := s.subsetEndpointGroups(endpoints, resolvers[svc])
		if err != nil {
			return nil, err
		}

		// now generate the load assignment for all subsets
		for subsetName, groups := range clusterEndpoints {
			clusterName := connect.ServiceSNI(svc.Name, subsetName, svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)
			la := makeLoadAssignment(
				clusterName,
				groups,
				cfgSnap.Locality,
			)
			resources = append(resources, la)
		}
	}

	return resources, nil
}

// subsetEndpointGroups returns the endpoint groups of each subset of a
// service. The key of the map is the subset name. The resolver can be nil.
func (s *ResourceGenerator) subsetEndpointGroups(
	endpoints structs.CheckServiceNodes,
	resolver *structs.ServiceResolverConfigEntry,
) (map[string][]loadAssignmentEndpointGroup, error) {
	clusterEndpoints := make(map[string][]loadAssignmentEndpointGroup)
	clusterEndpoints[UnnamedSubset] = []loadAssignmentEndpointGroup{{Endpoints: endpoints, OnlyPassing: false}}
	if resolver == nil {
		return clusterEndpoints, nil
	}

	// Collect the loadAssignmentEndpointGroups of all the subsets. Do this before the endpoints of the
	// default (unnamed) subset. The DefaultSubset of the service-resolver can change the endpoints of the
	// default cluster, so that it does not have all the service instances.
	for subsetName, subset := range resolver.Subsets {
		subsetEndpoints, err := s.filterSubsetEndpoints(&subset, endpoints)
		if err != nil {
			return nil, err
		}
		groups := []loadAssignmentEndpointGroup{{Endpoints: subsetEndpoints, OnlyPassing: subset.OnlyPassing}}
		clusterEndpoints[subsetName] = groups

		// if this subset is the default then override the unnamed subset with this configuration
		if subsetName == resolver.DefaultSubset {
			clusterEndpoints[UnnamedSubset] = groups
		}
	}
	return clusterEndpoints, nil
}

func (s *ResourceGenerator) makeEndpointsForOutgoingPeeredServices(
	cfgSnap *proxycfg.ConfigSnapshot,
) ([]proto.Message, error) {
	var resources []proto.Message

	// generate the endpoints for the linked service groups
	for _, serviceGroups := range cfgSnap.MeshGateway.PeeringServices {
		for sn, serviceGroup := range serviceGroups {
			if serviceGroup.UseCDS || len(serviceGroup.Nodes) == 0 {
				continue
			}

			node := serviceGroup.Nodes[0]
			if node.Service == nil {
				return nil, fmt.Errorf("couldn't get SNI for peered service %s", sn.String())
			}
			// Use the SNI of the cluster peer that accepts. So the remote mesh gateway
			// can tell an exported service from the usual mesh gateway route of a
			// service.
			clusterName := node.Service.Connect.PeerMeta.PrimarySNI()

			groups := []loadAssignmentEndpointGroup{{Endpoints: serviceGroup.Nodes, OnlyPassing: false}}

			la := makeLoadAssignment(
				clusterName,
				groups,
				// Use an empty key, so that it never matches. So the mesh gateway always
				// uses the WAN address of the remote mesh gateway.
				proxycfg.GatewayKey{},
			)
			resources = append(resources, la)
		}
	}

	return resources, nil
}

func makePeerServerEndpointsForMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	resources := make([]proto.Message, 0, len(cfgSnap.MeshGateway.PeerServers))

	// The peer server names are already in SNI notation:
	// server.<datacenter>.peering.<trust-domain>
	for name, servers := range cfgSnap.MeshGateway.PeerServers {
		if servers.UseCDS || len(servers.Addresses) == 0 {
			continue
		}

		es := make([]*envoy_endpoint_v3.LbEndpoint, 0, len(servers.Addresses))

		for _, address := range servers.Addresses {
			es = append(es, makeEndpoint(address.Address, address.Port))
		}

		cla := &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{
				{
					LbEndpoints: es,
				},
			},
		}

		resources = append(resources, cla)
	}

	return resources
}

func (s *ResourceGenerator) endpointsFromSnapshotIngressGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message
	createdClusters := make(map[proxycfg.UpstreamID]bool)
	for _, upstreams := range cfgSnap.IngressGateway.Upstreams {
		for i := range upstreams {
			u := &upstreams[i]
			uid := proxycfg.NewUpstreamID(u)

			// If we've already created endpoints for this upstream, skip it. Multiple listeners may
			// reference the same upstream, so we don't need to create duplicate endpoints in that case.
			if createdClusters[uid] {
				continue
			}

			es, err := s.endpointsFromDiscoveryChain(
				&uid,
				cfgSnap.IngressGateway.DiscoveryChain[uid],
				cfgSnap,
				proxycfg.GatewayKey{Datacenter: cfgSnap.Datacenter, Partition: u.DestinationPartition},
				u.Config,
				cfgSnap.IngressGateway.WatchedUpstreamEndpoints[uid],
				cfgSnap.IngressGateway.WatchedGatewayEndpoints[uid],
				false,
			)
			if err != nil {
				return nil, err
			}
			resources = append(resources, es...)
			createdClusters[uid] = true
		}
	}
	return resources, nil
}

func (s *ResourceGenerator) endpointsFromSnapshotAPIGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message
	createdClusters := make(map[proxycfg.UpstreamID]struct{})

	readyListeners := getReadyListeners(cfgSnap)

	for _, readyListener := range readyListeners {
		for i := range readyListener.upstreams {
			u := &readyListener.upstreams[i]
			uid := proxycfg.NewUpstreamID(u)

			// If we've already created endpoints for this upstream, skip it. Multiple listeners may
			// reference the same upstream, so we don't need to create duplicate endpoints in that case.
			_, ok := createdClusters[uid]
			if ok {
				continue
			}

			endpoints, err := s.endpointsFromDiscoveryChain(
				&uid,
				cfgSnap.APIGateway.DiscoveryChain[uid],
				cfgSnap,
				proxycfg.GatewayKey{Datacenter: cfgSnap.Datacenter, Partition: u.DestinationPartition},
				u.Config,
				cfgSnap.APIGateway.WatchedUpstreamEndpoints[uid],
				cfgSnap.APIGateway.WatchedGatewayEndpoints[uid],
				false,
			)
			if err != nil {
				return nil, err
			}

			resources = append(resources, endpoints...)
			createdClusters[uid] = struct{}{}
		}
	}
	return resources, nil
}

// used in clusters.go
func makeEndpoint(host string, port int) *envoy_endpoint_v3.LbEndpoint {
	return &envoy_endpoint_v3.LbEndpoint{
		HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
			Endpoint: &envoy_endpoint_v3.Endpoint{
				Address: makeAddress(host, port),
			},
		},
	}
}

func makePipeEndpoint(path string) *envoy_endpoint_v3.LbEndpoint {
	return &envoy_endpoint_v3.LbEndpoint{
		HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
			Endpoint: &envoy_endpoint_v3.Endpoint{
				Address: makePipeAddress(path, 0),
			},
		},
	}
}

// peerTargetGatewayMode returns the mesh gateway mode for a peered target
// of a discovery chain. A connect proxy uses the mode of its upstream. A
// gateway has no upstream config, so it uses the mode of the target. The
// chain compiler sets that mode from the proxy-defaults and service-defaults.
func peerTargetGatewayMode(
	kind structs.ServiceKind,
	upstreamMode structs.MeshGatewayMode,
	target *structs.DiscoveryTarget,
) structs.MeshGatewayMode {
	if kind == structs.ServiceKindConnectProxy || target == nil {
		return upstreamMode
	}
	return target.MeshGateway.Mode
}

func (s *ResourceGenerator) makeUpstreamLoadAssignmentForPeerService(
	cfgSnap *proxycfg.ConfigSnapshot,
	clusterName string,
	uid *proxycfg.UpstreamID,
	upstreamGatewayMode structs.MeshGatewayMode,
) (*envoy_endpoint_v3.ClusterLoadAssignment, error) {
	var la *envoy_endpoint_v3.ClusterLoadAssignment

	upstreamsSnapshot, err := cfgSnap.ToConfigSnapshotUpstreams()
	if err != nil {
		return la, err
	}

	if upstreamGatewayMode == structs.MeshGatewayModeNone {
		s.Logger.Warn(fmt.Sprintf("invalid mesh gateway mode 'none', defaulting to 'remote' for %q", uid))
	}

	// When the upstream has the local mesh gateway mode, make the load assignment
	// from the gateway endpoints, not from the endpoints of the upstream.
	if upstreamGatewayMode == structs.MeshGatewayModeLocal {
		// Use the upstreams of this proxy kind. An API gateway or an ingress
		// gateway has its own local mesh gateway watch.
		localGw, ok := upstreamsSnapshot.WatchedLocalGWEndpoints.Get(cfgSnap.Locality.String())
		if !ok {
			// local GW is not ready; return early
			return la, nil
		}
		la = makeLoadAssignment(
			clusterName,
			[]loadAssignmentEndpointGroup{
				{Endpoints: localGw},
			},
			cfgSnap.Locality,
		)
		return la, nil
	}

	// Also skip the peer instances that have a host name as their address.
	// EDS cannot resolve host names, so CDS gives them.
	if _, ok := upstreamsSnapshot.PeerUpstreamEndpointsUseHostnames[*uid]; ok {
		return la, nil
	}

	endpoints, ok := upstreamsSnapshot.PeerUpstreamEndpoints.Get(*uid)
	if !ok {
		return nil, nil
	}
	la = makeLoadAssignment(
		clusterName,
		[]loadAssignmentEndpointGroup{
			{Endpoints: endpoints},
		},
		proxycfg.GatewayKey{ /*empty so it never matches*/ },
	)
	return la, nil
}

func (s *ResourceGenerator) endpointsFromDiscoveryChain(
	uid *proxycfg.UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	cfgSnap *proxycfg.ConfigSnapshot,
	gatewayKey proxycfg.GatewayKey,
	upstreamConfigMap map[string]interface{},
	upstreamEndpoints map[string]structs.CheckServiceNodes,
	gatewayEndpoints map[string]structs.CheckServiceNodes,
	forMeshGateway bool,
) ([]proto.Message, error) {
	if chain == nil {
		if forMeshGateway {
			return nil, fmt.Errorf("missing discovery chain for %s", uid)
		}
		return nil, nil
	}

	if upstreamConfigMap == nil {
		upstreamConfigMap = make(map[string]interface{}) // TODO:needed?
	}

	in := &chainEndpointsInput{
		uid:               *uid,
		chain:             chain,
		cfgSnap:           cfgSnap,
		gatewayKey:        gatewayKey,
		upstreamEndpoints: upstreamEndpoints,
		gatewayEndpoints:  gatewayEndpoints,
		forMeshGateway:    forMeshGateway,
		mgwMode:           connectProxyUpstreamGatewayMode(cfgSnap, uid),
	}
	if !forMeshGateway {
		escapeHatch, err := s.endpointsEscapeHatchCluster(uid, chain, upstreamConfigMap)
		if err != nil {
			return nil, nil //nolint:nilerr // clusters.go returns this error. Here, the chain gets no endpoints.
		}
		in.escapeHatchCluster = escapeHatch
	}

	var resources []proto.Message
	// Find all resolver nodes.
	for _, node := range chain.Nodes {
		switch {
		case node == nil:
			return nil, fmt.Errorf("impossible to process a nil node")
		case node.Type != structs.DiscoveryGraphNodeTypeResolver:
			continue
		case node.Resolver == nil:
			return nil, fmt.Errorf("impossible to process a non-resolver node")
		}
		es, err := s.resolverNodeEndpoints(in, node, upstreamConfigMap)
		if err != nil {
			return nil, err
		}
		resources = append(resources, es...)
	}

	return resources, nil
}

// chainEndpointsInput is the input of the endpoints of one discovery chain.
type chainEndpointsInput struct {
	uid                proxycfg.UpstreamID
	chain              *structs.CompiledDiscoveryChain
	cfgSnap            *proxycfg.ConfigSnapshot
	gatewayKey         proxycfg.GatewayKey
	upstreamEndpoints  map[string]structs.CheckServiceNodes
	gatewayEndpoints   map[string]structs.CheckServiceNodes
	forMeshGateway     bool
	escapeHatchCluster *envoy_cluster_v3.Cluster
	mgwMode            structs.MeshGatewayMode
}

// connectProxyUpstreamGatewayMode returns the mesh gateway mode of the
// upstream config of a connect proxy. It returns the default mode when there
// is no upstream config.
func connectProxyUpstreamGatewayMode(cfgSnap *proxycfg.ConfigSnapshot, uid *proxycfg.UpstreamID) structs.MeshGatewayMode {
	// semscope: allow(NASA-P10-07) the mode applies also to an upstream that the proxy skips
	upstream, _ := cfgSnap.ConnectProxy.GetUpstream(uid, &cfgSnap.ProxyID.EnterpriseMeta)
	if upstream == nil {
		return structs.MeshGatewayModeDefault
	}
	return upstream.MeshGateway.Mode
}

// endpointsEscapeHatchCluster returns the cluster of the envoy_cluster_json
// escape hatch of the upstream. It returns nil when the upstream has no
// escape hatch, or when the discovery chain is not the default chain.
func (s *ResourceGenerator) endpointsEscapeHatchCluster(
	uid *proxycfg.UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	upstreamConfigMap map[string]interface{},
) (*envoy_cluster_v3.Cluster, error) {
	cfg, err := structs.ParseUpstreamConfigNoDefaults(upstreamConfigMap)
	if err != nil {
		// Do not fail on a config typo. Only log a warning. When there is an error,
		// the parse function returns the default config, so the code can continue.
		s.Logger.Warn("failed to parse", "upstream", uid,
			"error", err)
	}

	if cfg.EnvoyClusterJSON == "" {
		return nil, nil //nolint:nilnil // No escape hatch is not an error.
	}
	if !chain.Default {
		s.Logger.Warn("ignoring escape hatch setting, because a discovery chain is configured for",
			"discovery chain", chain.ServiceName, "upstream", uid,
			"envoy_cluster_json", chain.ServiceName)
		return nil, nil //nolint:nilnil // No escape hatch is not an error.
	}
	// If you haven't done anything to setup the discovery chain, then
	// you can use the envoy_cluster_json escape hatch.
	return makeClusterFromUserConfig(cfg.EnvoyClusterJSON)
}

// resolverNodeEndpoints returns the endpoints of the targets of one resolver
// node of a discovery chain.
func (s *ResourceGenerator) resolverNodeEndpoints(
	in *chainEndpointsInput,
	node *structs.DiscoveryGraphNode,
	upstreamConfigMap map[string]interface{},
) ([]proto.Message, error) {
	rawUpstreamConfig, err := structs.ParseUpstreamConfigNoDefaults(upstreamConfigMap)
	if err != nil {
		return nil, err
	}
	upstreamConfig := finalizeUpstreamConfig(&rawUpstreamConfig, in.chain, node.Resolver.ConnectTimeout)

	mappedTargets, err := s.mapDiscoChainTargets(in.cfgSnap, in.chain, node, upstreamConfig.Protocol, in.forMeshGateway)
	if err != nil {
		return nil, err
	}

	targetGroups, err := mappedTargets.groupedTargets()
	if err != nil {
		return nil, err
	}

	var resources []proto.Message
	for i := range targetGroups {
		la, err := s.targetGroupEndpoints(in, &targetGroups[i])
		if err != nil {
			return nil, err
		}
		if la != nil {
			resources = append(resources, la)
		}
	}
	return resources, nil
}

// targetGroupEndpoints returns the load assignment of one target group. It
// returns nil and no error when the group gets no load assignment.
func (s *ResourceGenerator) targetGroupEndpoints(
	in *chainEndpointsInput,
	groupedTarget *discoChainTargetGroup,
) (*envoy_endpoint_v3.ClusterLoadAssignment, error) {
	clusterName := groupedTarget.ClusterName
	if in.escapeHatchCluster != nil {
		clusterName = in.escapeHatchCluster.Name
	}
	switch len(groupedTarget.Targets) {
	case 0:
		s.trace("skipping endpoint generation for zero-length target group", "cluster", clusterName)
		return nil, nil
	case 1:
		// We expect one target so this passes through to continue setting the load assignment up.
	default:
		return nil, fmt.Errorf("cannot have more than one target")
	}
	ti := groupedTarget.Targets[0]
	s.trace("generating endpoints for", "cluster", clusterName, "targetID", ti.TargetID, "gatewayKey", in.gatewayKey)
	targetUID := proxycfg.NewUpstreamIDFromTargetID(ti.TargetID)
	if targetUID.Peer != "" {
		mode := peerTargetGatewayMode(in.cfgSnap.Kind, in.mgwMode, in.chain.Targets[ti.TargetID])
		return s.makeUpstreamLoadAssignmentForPeerService(in.cfgSnap, clusterName, &targetUID, mode)
	}

	if !in.forMeshGateway && in.escapeHatchCluster == nil &&
		len(remoteGatewayHostnameEndpoints(in.chain.Targets[ti.TargetID], in.gatewayKey, in.gatewayEndpoints)) > 0 {
		// The cluster uses DNS discovery for the host names of the
		// remote gateways. See remoteGatewayHostnameEndpoints.
		return nil, nil
	}

	endpointGroup, valid := makeLoadAssignmentEndpointGroup(
		in.chain.Targets,
		in.upstreamEndpoints,
		in.gatewayEndpoints,
		ti.TargetID,
		in.gatewayKey,
		in.forMeshGateway,
	)
	if !valid {
		s.trace("skipping endpoint generation for invalid target group", "cluster", clusterName)
		return nil, nil // Skip the cluster while the snapshot is not complete.
	}

	return makeLoadAssignment(
		clusterName,
		[]loadAssignmentEndpointGroup{endpointGroup},
		in.gatewayKey,
	), nil
}

func (s *ResourceGenerator) makeExportedUpstreamEndpointsForMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var resources []proto.Message

	// The key is the cluster name.
	populatedExportedClusters := make(map[string]struct{})
	for _, svc := range cfgSnap.MeshGatewayValidExportedServices() {
		chain := cfgSnap.MeshGateway.DiscoveryChain[svc]

		chainEndpoints, err := s.exportedChainEndpoints(cfgSnap, chain)
		if err != nil {
			return nil, err
		}

		uid := proxycfg.NewUpstreamIDFromServiceName(svc)
		clusterEndpoints, err := s.endpointsFromDiscoveryChain(
			&uid,
			chain,
			cfgSnap,
			cfgSnap.Locality,
			nil,
			chainEndpoints,
			nil,
			true,
		)
		if err != nil {
			return nil, err
		}
		for _, endpoints := range clusterEndpoints {
			clusterName := xdscommon.GetResourceName(endpoints)
			if _, ok := populatedExportedClusters[clusterName]; ok {
				continue
			}
			populatedExportedClusters[clusterName] = struct{}{}
			resources = append(resources, endpoints)
		}
	}
	return resources, nil
}

// exportedChainEndpoints returns the endpoints of each local target of an
// exported discovery chain. The key of the map is the target ID.
func (s *ResourceGenerator) exportedChainEndpoints(
	cfgSnap *proxycfg.ConfigSnapshot,
	chain *structs.CompiledDiscoveryChain,
) (map[string]structs.CheckServiceNodes, error) {
	chainEndpoints := make(map[string]structs.CheckServiceNodes)
	for _, target := range chain.Targets {
		if !cfgSnap.Locality.Matches(target.Datacenter, target.Partition) || target.Peer != "" {
			s.Logger.Warn("ignoring discovery chain target that crosses a datacenter, peer, or partition boundary in a mesh gateway",
				"target", target,
				"gatewayLocality", cfgSnap.Locality,
			)
			continue
		}

		endpoints, ok, err := s.exportedTargetEndpoints(cfgSnap, target)
		if err != nil {
			return nil, err
		}
		if ok {
			chainEndpoints[target.ID] = endpoints
		}
	}
	return chainEndpoints, nil
}

// exportedTargetEndpoints returns the endpoints of a local target of an
// exported discovery chain. The bool is false when the snapshot does not
// have the data of the target yet.
func (s *ResourceGenerator) exportedTargetEndpoints(
	cfgSnap *proxycfg.ConfigSnapshot,
	target *structs.DiscoveryTarget,
) (structs.CheckServiceNodes, bool, error) {
	targetSvc := target.ServiceName()

	endpoints, ok := cfgSnap.MeshGateway.ServiceGroups[targetSvc]
	if !ok {
		return nil, false, nil // ignore; not ready
	}
	if target.ServiceSubset == "" {
		return endpoints, true, nil
	}

	resolver, ok := cfgSnap.MeshGateway.ServiceResolvers[targetSvc]
	if !ok {
		return nil, false, nil // ignore; not ready
	}
	subset, ok := resolver.Subsets[target.ServiceSubset]
	if !ok {
		return nil, false, nil // ignore; not ready
	}

	subsetEndpoints, err := s.filterSubsetEndpoints(&subset, endpoints)
	if err != nil {
		return nil, false, err
	}
	return subsetEndpoints, true, nil
}

type loadAssignmentEndpointGroup struct {
	Endpoints      structs.CheckServiceNodes
	OnlyPassing    bool
	OverrideHealth envoy_core_v3.HealthStatus
}

func makeLoadAssignment(clusterName string, endpointGroups []loadAssignmentEndpointGroup, localKey proxycfg.GatewayKey) *envoy_endpoint_v3.ClusterLoadAssignment {
	cla := &envoy_endpoint_v3.ClusterLoadAssignment{
		ClusterName: clusterName,
		Endpoints:   make([]*envoy_endpoint_v3.LocalityLbEndpoints, 0, len(endpointGroups)),
	}

	if len(endpointGroups) > 1 {
		cla.Policy = &envoy_endpoint_v3.ClusterLoadAssignment_Policy{
			// This value is large. So the failover starts only when no
			// instance is healthy.
			OverprovisioningFactor: makeUint32Value(100000),
		}
	}

	for priority, endpointGroup := range endpointGroups {
		endpoints := endpointGroup.Endpoints
		es := make([]*envoy_endpoint_v3.LbEndpoint, 0, len(endpoints))

		for _, ep := range endpoints {
			// TODO (mesh-gateway): use the translate_wan_addrs config here, or always use the WAN address across datacenters?
			_, addr, port := ep.BestAddress(!localKey.Matches(ep.Node.Datacenter, ep.Node.PartitionOrDefault()))
			healthStatus, weight := calculateEndpointHealthAndWeight(ep, endpointGroup.OnlyPassing)

			if endpointGroup.OverrideHealth != envoy_core_v3.HealthStatus_UNKNOWN {
				healthStatus = endpointGroup.OverrideHealth
			}

			endpoint := &envoy_endpoint_v3.Endpoint{
				Address: makeAddress(addr, port),
			}
			es = append(es, &envoy_endpoint_v3.LbEndpoint{
				HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
					Endpoint: endpoint,
				},
				HealthStatus:        healthStatus,
				LoadBalancingWeight: makeUint32Value(weight),
			})
		}

		cla.Endpoints = append(cla.Endpoints, &envoy_endpoint_v3.LocalityLbEndpoints{
			Priority:    uint32(priority),
			LbEndpoints: es,
		})
	}

	return cla
}

func makeLoadAssignmentEndpointGroup(
	targets map[string]*structs.DiscoveryTarget,
	targetHealth map[string]structs.CheckServiceNodes,
	gatewayHealth map[string]structs.CheckServiceNodes,
	targetID string,
	localKey proxycfg.GatewayKey,
	forMeshGateway bool,
) (loadAssignmentEndpointGroup, bool) {
	realEndpoints, ok := targetHealth[targetID]
	if !ok {
		// Skip the cluster while the snapshot is not complete.
		return loadAssignmentEndpointGroup{}, false
	}
	target := targets[targetID]

	var gatewayKey proxycfg.GatewayKey

	switch target.MeshGateway.Mode {
	case structs.MeshGatewayModeRemote:
		gatewayKey.Datacenter = target.Datacenter
		gatewayKey.Partition = target.Partition
	case structs.MeshGatewayModeLocal:
		gatewayKey = localKey
	case structs.MeshGatewayModeDefault, structs.MeshGatewayModeNone:
		// No gateway. The gateway key stays empty.
	}

	if forMeshGateway || gatewayKey.IsEmpty() || localKey.Matches(target.Datacenter, target.Partition) {
		// Gateways are not needed if the request isn't for a remote DC or partition.
		return loadAssignmentEndpointGroup{
			Endpoints:   realEndpoints,
			OnlyPassing: target.Subset.OnlyPassing,
		}, true
	}

	// With a mesh gateway, use the endpoints of the gateway.
	gatewayEndpoints, ok := gatewayHealth[gatewayKey.String()]
	if !ok {
		// Skip the cluster while the snapshot is not complete.
		return loadAssignmentEndpointGroup{}, false
	}

	// But use the health of the real backend service.
	overallHealth := envoy_core_v3.HealthStatus_UNHEALTHY
	for _, ep := range realEndpoints {
		// semscope: allow(NASA-P10-07) only the health status is necessary here, not the weight
		health, _ := calculateEndpointHealthAndWeight(ep, target.Subset.OnlyPassing)
		if health == envoy_core_v3.HealthStatus_HEALTHY {
			overallHealth = envoy_core_v3.HealthStatus_HEALTHY
			break
		}
	}

	return loadAssignmentEndpointGroup{
		Endpoints:      gatewayEndpoints,
		OverrideHealth: overallHealth,
	}, true
}

func calculateEndpointHealthAndWeight(
	ep structs.CheckServiceNode,
	onlyPassing bool,
) (healthStatus envoy_core_v3.HealthStatus, weight int) {
	healthStatus = envoy_core_v3.HealthStatus_HEALTHY
	weight = 1
	if ep.Service.Weights != nil {
		weight = ep.Service.Weights.Passing
	}

	for _, chk := range ep.Checks {
		if chk.Status == api.HealthCritical {
			healthStatus = envoy_core_v3.HealthStatus_UNHEALTHY
		}
		if onlyPassing && chk.Status != api.HealthPassing {
			healthStatus = envoy_core_v3.HealthStatus_UNHEALTHY
		}
		if chk.Status == api.HealthWarning && ep.Service.Weights != nil {
			weight = ep.Service.Weights.Warning
		}
	}
	// Keep the weights in the limits of Envoy. A zero weight means that the
	// Warning weight (usually) or the `Passing` weight (not usual) is 0. Then the
	// instance is unhealthy and gets no traffic.
	if weight < 1 {
		healthStatus = envoy_core_v3.HealthStatus_UNHEALTHY
		weight = 1
	}
	if weight > 128 {
		weight = 128
	}
	return healthStatus, weight
}
