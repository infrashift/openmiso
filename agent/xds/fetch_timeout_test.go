// Copyright (c) HashiCorp, Inc.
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

func TestParseXDSFetchTimeout(t *testing.T) {
	t.Parallel()

	d, err := parseXDSFetchTimeout(nil)
	require.NoError(t, err)
	require.Nil(t, d)

	d, err = parseXDSFetchTimeout(map[string]interface{}{"xds_fetch_timeout_ms": "30000"})
	require.NoError(t, err)
	require.Equal(t, 30*time.Second, d.AsDuration())

	for _, bad := range []interface{}{-1, 600001, "abc"} {
		_, err = parseXDSFetchTimeout(map[string]interface{}{"xds_fetch_timeout_ms": bad})
		require.Error(t, err, "%v", bad)
	}
}

// TestClustersFromSnapshot_XDSFetchTimeout checks that xds_fetch_timeout_ms
// sets the initial fetch timeout of each EDS cluster of a proxy.
func TestClustersFromSnapshot_XDSFetchTimeout(t *testing.T) {
	t.Parallel()

	snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
		ns.Proxy.Config["xds_fetch_timeout_ms"] = 45000
	}, nil)
	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	sf, err := xdscommon.DetermineSupportedProxyFeaturesFromString(xdscommon.EnvoyVersions()[0])
	require.NoError(t, err)
	g.ProxyFeatures = sf

	clusters, err := g.clustersFromSnapshot(snap)
	require.NoError(t, err)
	eds := 0
	for _, m := range clusters {
		c, ok := m.(*envoy_cluster_v3.Cluster)
		require.True(t, ok)
		if c.GetEdsClusterConfig() == nil {
			continue
		}
		eds++
		require.Equal(t, 45*time.Second, c.EdsClusterConfig.EdsConfig.InitialFetchTimeout.AsDuration(), c.Name)
	}
	require.NotZero(t, eds)
}
