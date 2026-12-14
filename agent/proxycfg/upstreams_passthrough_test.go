// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// passthroughNode returns a node of an upstream target that a transparent
// proxy dials directly.
func passthroughNode(addr string, idx uint64) structs.CheckServiceNode {
	return structs.CheckServiceNode{
		Node: &structs.Node{Node: "node-" + addr, Address: addr, Datacenter: "dc1"},
		Service: &structs.NodeService{
			Service: "db",
			Address: addr,
			Proxy: structs.ConnectProxyConfig{
				TransparentProxy: structs.TransparentProxyConfig{DialedDirectly: true},
			},
			RaftIndex: structs.RaftIndex{ModifyIndex: idx},
		},
	}
}

// TestHandleUpdateUpstreams_PassthroughsOfEachTarget verifies that an update
// of one target of an upstream keeps the passthrough addresses of the other
// targets. Before, each update replaced the passthroughs of the whole
// upstream, but kept the indices of the other targets.
func TestHandleUpdateUpstreams_PassthroughsOfEachTarget(t *testing.T) {
	const (
		primary  = "db.default.default.dc1"
		failover = "db-failover.default.default.dc1"
	)
	uid := NewUpstreamIDFromServiceName(structs.NewServiceName("db", nil))

	h := &handlerUpstreams{handlerState: handlerState{
		stateConfig: stateConfig{logger: logging.NewDiscard()},
		serviceInstance: serviceInstance{
			kind:     structs.ServiceKindConnectProxy,
			proxyCfg: structs.ConnectProxyConfig{Mode: structs.ProxyModeTransparent},
		},
	}}
	snap := &ConfigSnapshot{
		Kind:     structs.ServiceKindConnectProxy,
		Locality: GatewayKey{Datacenter: "dc1", Partition: "default"},
	}
	us := &snap.ConnectProxy.ConfigSnapshotUpstreams
	us.WatchedUpstreamEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	us.PassthroughUpstreams = make(map[UpstreamID]map[string]map[string]struct{})
	us.PassthroughIndices = make(map[string]indexedTarget)

	update := func(targetID string, nodes ...structs.CheckServiceNode) {
		t.Helper()
		err := h.handleUpdateUpstreams(context.Background(), UpdateEvent{
			CorrelationID: "upstream-target:" + targetID + ":" + uid.String(),
			Result:        &structs.IndexedCheckServiceNodes{Nodes: nodes},
		}, snap)
		require.NoError(t, err)
	}

	update(primary, passthroughNode("10.0.0.1", 10))
	update(failover, passthroughNode("10.0.0.2", 11))

	require.Equal(t, map[string]map[string]struct{}{
		primary:  {"10.0.0.1": {}},
		failover: {"10.0.0.2": {}},
	}, us.PassthroughUpstreams[uid])
	require.Len(t, us.PassthroughIndices, 2)

	// A target without nodes loses its passthroughs. The other target keeps
	// its passthroughs.
	update(primary)

	require.Equal(t, map[string]map[string]struct{}{
		failover: {"10.0.0.2": {}},
	}, us.PassthroughUpstreams[uid])
	require.Equal(t, map[string]indexedTarget{
		"10.0.0.2": {upstreamID: uid, targetID: failover, idx: 11},
	}, us.PassthroughIndices)
}
