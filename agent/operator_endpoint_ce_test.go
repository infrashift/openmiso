// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/raft"
	autopilot "github.com/hashicorp/raft-autopilot"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/stretchr/testify/require"
)

func TestOperator_Usage(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := NewTestAgent(t, "")
	defer a.Shutdown()
	req, err := http.NewRequest("GET", "/v1/operator/usage", nil)
	require.NoError(t, err)

	// Register a few services
	require.NoError(t, upsertTestService(a.RPC, "", "dc1", "web", "test-node", "", func(svc *structs.NodeService) {
		svc.ID = "web1"
	}))
	require.NoError(t, upsertTestService(a.RPC, "", "dc1", "web", "test-node", "", func(svc *structs.NodeService) {
		svc.ID = "web2"
	}))
	require.NoError(t, upsertTestService(a.RPC, "", "dc1", "db", "test-node", ""))
	require.NoError(t, upsertTestService(a.RPC, "", "dc1", "web-proxy", "test-node", "", func(svc *structs.NodeService) {
		svc.Kind = structs.ServiceKindConnectProxy
		svc.Proxy = structs.ConnectProxyConfig{
			DestinationServiceName: "web",
			DestinationServiceID:   "web1",
		}
	}))

	// Add connect-native service to check that we include it in the billable service instances
	require.NoError(t, upsertTestService(a.RPC, "", "dc1", "connect-native-app", "test-node", "", func(svc *structs.NodeService) {
		svc.Connect.Native = true
	}))

	expected := map[string]structs.ServiceUsage{
		"dc1": {
			Services:         5,
			ServiceInstances: 6,
			ConnectServiceInstances: map[string]int{
				"api-gateway":         0,
				"connect-native":      1,
				"connect-proxy":       1,
				"ingress-gateway":     0,
				"mesh-gateway":        0,
				"terminating-gateway": 0,
			},
			// 4 = 6 total service instances - 1 connect proxy - 1 consul service
			BillableServiceInstances: 4,
			Nodes:                    2,
		},
	}
	// The leader registers the consul service after the agent starts. Wait
	// until the usage includes it.
	retry.Run(t, func(r *retry.R) {
		raw, err := a.srv.OperatorUsage(httptest.NewRecorder(), req)
		require.NoError(r, err)
		usage, ok := raw.(structs.Usage)
		require.True(r, ok)
		require.Equal(r, expected, usage.Usage)
	})
}

func upsertTestService(rpc rpcFn, secret, datacenter, name, node, partition string, modifyFuncs ...func(*structs.NodeService)) error {
	req := structs.RegisterRequest{
		Datacenter:     datacenter,
		Node:           node,
		SkipNodeUpdate: true,
		Service: &structs.NodeService{
			ID:      name,
			Service: name,
			Port:    8080,
		},
		WriteRequest: structs.WriteRequest{Token: secret},
	}

	for _, modify := range modifyFuncs {
		modify(req.Service)
	}

	var out struct{}
	return rpc(context.Background(), "Catalog.Register", &req, &out)
}

// TestAutopilotStateToAPI_ReadReplicas checks the fields of the read replicas
// (ADR-0027).
func TestAutopilotStateToAPI_ReadReplicas(t *testing.T) {
	servers := make(map[raft.ServerID]*autopilot.ServerState)
	for id, nodeType := range map[raft.ServerID]autopilot.NodeType{"c": "read-replica", "a": autopilot.NodeVoter, "b": "read-replica"} {
		servers[id] = &autopilot.ServerState{Server: autopilot.Server{ID: id, NodeType: nodeType}}
	}
	out := autopilotToAPIState(&autopilot.State{Servers: servers, Voters: []raft.ServerID{"a"}})
	require.Equal(t, []string{"b", "c"}, out.ReadReplicas)
	require.Equal(t, []string{"a"}, out.Voters)
	require.False(t, out.Servers["a"].ReadReplica)
	require.True(t, out.Servers["b"].ReadReplica)
}
