// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"
	"time"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// findCluster returns the cluster with the name, or nil.
func findCluster(t *testing.T, clusters []*envoy_cluster_v3.Cluster, name string) *envoy_cluster_v3.Cluster {
	t.Helper()
	for _, c := range clusters {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// generateClusters returns the clusters of the snapshot.
func generateClusters(t *testing.T, snap *proxycfg.ConfigSnapshot) []*envoy_cluster_v3.Cluster {
	t.Helper()
	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	msgs, err := g.clustersFromSnapshot(snap)
	require.NoError(t, err)

	clusters := make([]*envoy_cluster_v3.Cluster, 0, len(msgs))
	for _, msg := range msgs {
		c, ok := msg.(*envoy_cluster_v3.Cluster)
		require.True(t, ok, "the resource is not a cluster: %T", msg)
		clusters = append(clusters, c)
	}
	return clusters
}

// TestClusters_IngressFailoverWithLimits makes sure that an ingress gateway
// with a failover chain and default limits gets its clusters. Before the fix,
// the aggregate cluster had no circuit breakers, and the limits caused a nil
// pointer panic.
func TestClusters_IngressFailoverWithLimits(t *testing.T) {
	snap := proxycfg.TestConfigSnapshotIngressGateway(t, true, "tcp", "failover", nil,
		func(entry *structs.IngressGatewayConfigEntry) {
			entry.Defaults = &structs.IngressServiceConfig{MaxConnections: 2048}
		}, nil)

	clusters := generateClusters(t, snap)

	var aggregates int
	for _, c := range clusters {
		require.NotNil(t, c.CircuitBreakers, "cluster %s has no circuit breakers", c.Name)
		require.Len(t, c.CircuitBreakers.Thresholds, 1, "cluster %s", c.Name)
		require.Equal(t, uint32(2048), c.CircuitBreakers.Thresholds[0].MaxConnections.GetValue(), "cluster %s", c.Name)
		if c.GetClusterType().GetName() == "envoy.clusters.aggregate" {
			aggregates++
		}
	}
	require.Equal(t, 1, aggregates, "the failover chain must have one aggregate cluster")
}

// TestClusters_BadProxyConfigValue makes sure that a proxy config value with
// a wrong type gives only a warning, as for the listeners. Before the fix,
// the parse error caused the failure of all the clusters of the proxy.
func TestClusters_BadProxyConfigValue(t *testing.T) {
	snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
		ns.Proxy.Config["local_connect_timeout_ms"] = "not-a-number"
	}, nil)

	clusters := generateClusters(t, snap)

	app := findCluster(t, clusters, xdscommon.LocalAppClusterName)
	require.NotNil(t, app, "the local app cluster is missing")
	require.Equal(t, 5*time.Second, app.ConnectTimeout.AsDuration(), "the cluster must use the default timeout")
}

// TestParseConfig_DefaultsOnError makes sure that the parse functions return
// the defaults when a value has a wrong type, as their documents tell. Before
// the fix, they returned a connect timeout of 0, which Envoy rejects.
func TestParseConfig_DefaultsOnError(t *testing.T) {
	proxyCfg, err := ParseProxyConfig(map[string]interface{}{"local_connect_timeout_ms": "not-a-number"})
	require.Error(t, err)
	require.Equal(t, 5000, proxyCfg.LocalConnectTimeoutMs)
	require.Equal(t, protocolTCP, proxyCfg.Protocol)

	gwCfg, err := ParseGatewayConfig(map[string]interface{}{"connect_timeout_ms": "not-a-number"})
	require.Error(t, err)
	require.Equal(t, 5000, gwCfg.ConnectTimeoutMs)
}
