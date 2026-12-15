// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/testrpc"
)

// panicEndpoint is an RPC endpoint with a defect.
type panicEndpoint struct{}

// Panic always panics.
func (panicEndpoint) Panic(_ *structs.DCSpecificRequest, _ *string) error {
	assert.That(false, "a defect in a handler")
	return nil
}

// TestRPC_HandlerPanic checks that a panic in a handler gives an error to the
// caller, and that the server continues.
func TestRPC_HandlerPanic(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	_, srv := testServerWithConfig(t)
	require.NoError(t, srv.rpcServer.RegisterName("Defect", panicEndpoint{}))
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	_, client := testClient(t)
	joinLAN(t, client, srv)
	testrpc.WaitForTestAgent(t, client.RPC, "dc1")

	args := structs.DCSpecificRequest{Datacenter: "dc1"}
	var reply string
	require.ErrorContains(t, srv.RPC(t.Context(), "Defect.Panic", &args, &reply), "panic serving request")
	require.Error(t, client.RPC(t.Context(), "Defect.Panic", &args, &reply))

	var nodes structs.IndexedNodes
	require.NoError(t, client.RPC(t.Context(), "Catalog.ListNodes", &args, &nodes))
	require.NotEmpty(t, nodes.Nodes)
}
