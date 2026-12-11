// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	msgpackrpc "github.com/hashicorp/consul-net-rpc/net-rpc-msgpackrpc"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/testrpc"
	"github.com/infrashift/openmiso/types"
)

const testCatalogVetRules = `
node "mine" {
	policy = "write"
}
node "shared-node" {
	policy = "read"
}
service "mine-svc" {
	policy = "write"
}
`

const testVictimNodeID = types.NodeID("2e9c5b62-5b0c-4c1e-9a4f-3c6a3b0b7f11")

func TestCatalog_VetStoredObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	dir1, s1 := testServerWithConfig(t, func(c *Config) {
		c.PrimaryDatacenter = "dc1"
		c.ACLsEnabled = true
		c.ACLInitialManagementToken = "root"
		c.ACLResolverSettings.ACLDefaultPolicy = "deny"
	})
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir1)) })
	t.Cleanup(func() { require.NoError(t, s1.Shutdown()) })
	codec := rpcClient(t, s1)
	t.Cleanup(func() {
		if err := codec.Close(); err != nil {
			t.Logf("failed to close the RPC client: %v", err)
		}
	})
	testrpc.WaitForLeader(t, s1.RPC, "dc1")

	store := s1.fsm.State()
	require.NoError(t, store.EnsureRegistration(1, &structs.RegisterRequest{
		Node:    "victim-node",
		ID:      testVictimNodeID,
		Address: "127.0.0.2",
	}))
	require.NoError(t, store.EnsureRegistration(2, &structs.RegisterRequest{
		Node:    "shared-node",
		Address: "127.0.0.3",
		Service: &structs.NodeService{ID: "victim-svc", Service: "victim-svc"},
		Checks: structs.HealthChecks{{
			Node:        "shared-node",
			CheckID:     "victim-check",
			ServiceID:   "victim-svc",
			ServiceName: "victim-svc",
			Status:      api.HealthPassing,
		}},
	}))
	require.NoError(t, store.EnsureRegistration(3, &structs.RegisterRequest{
		Node:    "shared-node",
		Address: "127.0.0.3",
		Service: &structs.NodeService{ID: "mine-svc", Service: "mine-svc"},
	}))
	require.NoError(t, store.EnsureRegistration(4, &structs.RegisterRequest{
		Node:     "imported-node",
		Address:  "127.0.0.4",
		PeerName: "peer1",
	}))

	token := createTokenFull(t, codec, testCatalogVetRules).SecretID

	storedCheck := func(t *testing.T) *structs.HealthCheck {
		t.Helper()
		_, check, err := store.NodeCheck("shared-node", "victim-check", nil, "")
		require.NoError(t, err)
		require.NotNil(t, check)
		return check
	}

	t.Run("register cannot take the ID of a different node", func(t *testing.T) {
		// CVE-2026-87090.
		arg := structs.RegisterRequest{
			Datacenter:   "dc1",
			Node:         "mine",
			ID:           testVictimNodeID,
			Address:      "127.0.0.5",
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out struct{}
		err := msgpackrpc.CallWithCodec(codec, "Catalog.Register", &arg, &out)
		require.True(t, acl.IsErrPermissionDenied(err), "error: %v", err)

		_, node, err := store.GetNode("victim-node", nil, "")
		require.NoError(t, err)
		require.NotNil(t, node)
	})

	t.Run("register cannot move the check of a different service", func(t *testing.T) {
		// CVE-2026-115804.
		arg := structs.RegisterRequest{
			Datacenter:     "dc1",
			Node:           "shared-node",
			SkipNodeUpdate: true,
			Checks: structs.HealthChecks{{
				Node:      "shared-node",
				CheckID:   "victim-check",
				ServiceID: "mine-svc",
				Status:    api.HealthCritical,
			}},
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out struct{}
		err := msgpackrpc.CallWithCodec(codec, "Catalog.Register", &arg, &out)
		require.True(t, acl.IsErrPermissionDenied(err), "error: %v", err)
		require.Equal(t, "victim-svc", storedCheck(t).ServiceID)
	})

	t.Run("register of a new check on the own service", func(t *testing.T) {
		arg := structs.RegisterRequest{
			Datacenter:     "dc1",
			Node:           "shared-node",
			SkipNodeUpdate: true,
			Checks: structs.HealthChecks{{
				Node:      "shared-node",
				CheckID:   "mine-check",
				ServiceID: "mine-svc",
				Status:    api.HealthPassing,
			}},
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out struct{}
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Catalog.Register", &arg, &out))
	})

	t.Run("transaction check write uses the stored service name", func(t *testing.T) {
		// The request names the own service, but the service ID is the
		// ID of a different service.
		arg := structs.TxnRequest{
			Datacenter: "dc1",
			Ops: structs.TxnOps{{Check: &structs.TxnCheckOp{
				Verb: api.CheckSet,
				Check: structs.HealthCheck{
					Node:        "shared-node",
					CheckID:     "victim-check",
					ServiceID:   "victim-svc",
					ServiceName: "mine-svc",
					Status:      api.HealthCritical,
				},
			}}},
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out structs.TxnResponse
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Txn.Apply", &arg, &out))
		require.Len(t, out.Errors, 1)
		require.Contains(t, out.Errors[0].What, "Permission denied")
		require.Equal(t, api.HealthPassing, storedCheck(t).Status)
	})

	t.Run("deregister cannot remove peer-imported data", func(t *testing.T) {
		// CVE-2026-87107. A management token also gets the error.
		arg := structs.DeregisterRequest{
			Datacenter:   "dc1",
			Node:         "imported-node",
			PeerName:     "peer1",
			WriteRequest: structs.WriteRequest{Token: "root"},
		}
		var out struct{}
		err := msgpackrpc.CallWithCodec(codec, "Catalog.Deregister", &arg, &out)
		require.ErrorContains(t, err, catalogPeerWriteMsg)

		_, node, err := store.GetNode("imported-node", nil, "peer1")
		require.NoError(t, err)
		require.NotNil(t, node)
	})
}
