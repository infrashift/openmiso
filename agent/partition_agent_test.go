// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestAgent_ClientInPartition checks a client agent with the partition
// setting (ADR-0025 step 6). The client joins the LAN port of a server.
// Its node and its services go into the catalog of the partition, not into
// the catalog of default.
func TestAgent_ClientInPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	server := NewTestAgent(t, "")
	t.Cleanup(func() {
		if err := server.Shutdown(); err != nil {
			t.Logf("cannot stop the server agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, server.RPC, "dc1")
	var created structs.Partition
	upsert := structs.PartitionApplyRequest{Datacenter: "dc1", Op: structs.PartitionOpUpsert, Partition: structs.Partition{Name: "p1"}}
	require.NoError(t, server.RPC(t.Context(), "Partition.Apply", &upsert, &created))

	client := NewTestAgent(t, `
		server:    false
		bootstrap: false
		partition: "P1"
	`)
	t.Cleanup(func() {
		if err := client.Shutdown(); err != nil {
			t.Logf("cannot stop the client agent: %v", err)
		}
	})
	require.Equal(t, "p1", client.AgentEnterpriseMeta().PartitionOrDefault())

	addr := fmt.Sprintf("127.0.0.1:%d", server.Config.SerfPortLAN)
	retry.Run(t, func(r *retry.R) {
		// The server starts the pool of the partition after the write.
		_, joinErr := client.JoinLAN([]string{addr}, client.AgentEnterpriseMeta())
		require.NoError(r, joinErr)
		require.Len(r, client.LANMembersInAgentPartition(), 2)
	})

	// The register does an RPC. The router of the client gets the server
	// from a serf event, after the members show the server.
	retry.Run(t, func(r *retry.R) {
		body := strings.NewReader(`{"Name": "web", "Port": 8080}`)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/agent/service/register", body)
		resp := httptest.NewRecorder()
		client.srv.h.ServeHTTP(resp, req)
		require.Equal(r, http.StatusOK, resp.Code, resp.Body.String())
	})

	// A request for another partition fails with a client error.
	registerIn := func(partition string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/agent/service/register?partition="+partition,
			strings.NewReader(`{"Name": "api", "Port": 8081}`))
		resp := httptest.NewRecorder()
		client.srv.h.ServeHTTP(resp, req)
		return resp
	}
	unknown := registerIn("p2")
	require.Equal(t, http.StatusBadRequest, unknown.Code, unknown.Body.String())
	require.Contains(t, unknown.Body.String(), "partition not found")
	upsert.Partition = structs.Partition{Name: "p2"}
	require.NoError(t, server.RPC(t.Context(), "Partition.Apply", &upsert, &created))
	other := registerIn("p2")
	require.Equal(t, http.StatusBadRequest, other.Code, other.Body.String())
	require.Contains(t, other.Body.String(), `the agent is in the partition "p1"`)

	serviceNodes := func(r require.TestingT, partition string) structs.ServiceNodes {
		args := structs.ServiceSpecificRequest{
			Datacenter:     "dc1",
			ServiceName:    "web",
			EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(partition, ""),
		}
		var out structs.IndexedServiceNodes
		require.NoError(r, server.RPC(t.Context(), "Catalog.ServiceNodes", &args, &out))
		return out.ServiceNodes
	}
	retry.Run(t, func(r *retry.R) {
		nodes := serviceNodes(r, "p1")
		require.Len(r, nodes, 1)
		require.Equal(r, client.Config.NodeName, nodes[0].Node)
		require.Equal(r, "p1", nodes[0].PartitionOrDefault())
	})
	require.Empty(t, serviceNodes(t, ""), "the service is not in the catalog of default")
}
