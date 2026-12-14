// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/types"
)

// TestRemoteGatewayHostnames checks that a proxy in remote mesh gateway mode
// uses DNS discovery, and not EDS, for a remote gateway with a host name.
func TestRemoteGatewayHostnames(t *testing.T) {
	t.Parallel()

	gateway := func(id, lan, wan string) structs.CheckServiceNode {
		return structs.CheckServiceNode{
			Node: &structs.Node{ID: types.NodeID("mesh-gateway-" + id), Node: "mesh-gateway", Address: lan, Datacenter: "dc2"},
			Service: structs.TestNodeServiceMeshGatewayWithAddrs(t, lan, 8443,
				structs.ServiceAddress{Address: lan, Port: 8443},
				structs.ServiceAddress{Address: wan, Port: 443}),
		}
	}
	upstreams := structs.TestUpstreams(t, false)
	dbUID := proxycfg.NewUpstreamID(&upstreams[0])
	snap := proxycfg.TestConfigSnapshotDiscoveryChain(t, "failover-through-remote-gateway", false, nil,
		[]proxycfg.UpdateEvent{{
			CorrelationID: "mesh-gateway:dc2:" + dbUID.String(),
			Result: &structs.IndexedCheckServiceNodes{Nodes: structs.CheckServiceNodes{
				gateway("1", "10.0.1.1", "gw.dc2.example.com"),
				gateway("2", "10.0.1.2", "198.18.1.2"),
			}},
		}})

	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	sf, err := xdscommon.DetermineSupportedProxyFeaturesFromString(xdscommon.EnvoyVersions()[0])
	require.NoError(t, err)
	g.ProxyFeatures = sf

	// The resolver of db fails over to dc2. The second failover target is dc2.
	const dc2Cluster = "failover-target~1~db.default.dc1.internal.11111111-2222-3333-4444-555555555555.miso"

	clusters, err := g.clustersFromSnapshot(snap)
	require.NoError(t, err)
	var found *envoy_cluster_v3.Cluster
	for _, m := range clusters {
		c, ok := m.(*envoy_cluster_v3.Cluster)
		require.True(t, ok)
		if c.Name == dc2Cluster {
			found = c
		}
	}
	require.NotNil(t, found, "no cluster %s", dc2Cluster)
	require.Equal(t, envoy_cluster_v3.Cluster_LOGICAL_DNS, found.GetType())
	require.Nil(t, found.EdsClusterConfig)
	addr := found.LoadAssignment.Endpoints[0].LbEndpoints[0].GetEndpoint().Address.GetSocketAddress()
	require.Equal(t, "gw.dc2.example.com", addr.Address)
	require.Equal(t, uint32(443), addr.GetPortValue())

	endpoints, err := g.endpointsFromSnapshot(snap)
	require.NoError(t, err)
	for _, m := range endpoints {
		cla, ok := m.(*envoy_endpoint_v3.ClusterLoadAssignment)
		require.True(t, ok)
		require.NotEqual(t, dc2Cluster, cla.ClusterName, "EDS must skip a host name cluster")
	}
}

func TestRemoteGatewayHostnameEndpoints(t *testing.T) {
	t.Parallel()

	local := proxycfg.GatewayKey{Datacenter: "dc1", Partition: "default"}
	hostname := structs.CheckServiceNode{
		Node: &structs.Node{Node: "gw", Datacenter: "dc2"},
		Service: structs.TestNodeServiceMeshGatewayWithAddrs(t, "10.0.1.1", 8443,
			structs.ServiceAddress{Address: "10.0.1.1", Port: 8443},
			structs.ServiceAddress{Address: "gw.dc2.example.com", Port: 443}),
	}
	gateways := map[string]structs.CheckServiceNodes{
		proxycfg.GatewayKey{Datacenter: "dc2", Partition: "default"}.String(): {hostname},
	}
	target := func(dc string, mode structs.MeshGatewayMode) *structs.DiscoveryTarget {
		return &structs.DiscoveryTarget{Datacenter: dc, Partition: "default", MeshGateway: structs.MeshGatewayConfig{Mode: mode}}
	}

	require.Len(t, remoteGatewayHostnameEndpoints(target("dc2", structs.MeshGatewayModeRemote), local, gateways), 1)
	require.Empty(t, remoteGatewayHostnameEndpoints(target("dc2", structs.MeshGatewayModeLocal), local, gateways))
	require.Empty(t, remoteGatewayHostnameEndpoints(target("dc1", structs.MeshGatewayModeRemote), local, gateways))
	require.Empty(t, remoteGatewayHostnameEndpoints(nil, local, gateways))
}
