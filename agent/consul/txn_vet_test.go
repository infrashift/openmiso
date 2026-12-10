// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	msgpackrpc "github.com/hashicorp/consul-net-rpc/net-rpc-msgpackrpc"

	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/testrpc"
	"github.com/hashicorp/consul/types"
)

func TestVetTxnOpShape(t *testing.T) {
	t.Parallel()

	kv := &structs.TxnKVOp{Verb: api.KVGet, DirEnt: structs.DirEntry{Key: "k"}}
	session := &structs.TxnSessionOp{Verb: api.SessionDelete}
	//nolint:staticcheck // The test sends the deprecated operation to check that the server rejects it.
	intention := &structs.TxnIntentionOp{Op: structs.IntentionOpDelete}

	cases := []struct {
		name    string
		op      *structs.TxnOp
		wantErr string
	}{
		{name: "nil operation", op: nil, wantErr: "no operation specified"},
		{name: "empty operation", op: &structs.TxnOp{}, wantErr: "no operation specified"},
		{name: "one field", op: &structs.TxnOp{KV: kv}},
		{name: "two fields", op: &structs.TxnOp{KV: kv, Session: session}, wantErr: "exactly one"},
		{name: "intention from a client", op: &structs.TxnOp{Intention: intention}, wantErr: "internal to the server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := vetTxnOpShape(tc.op)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

const testTxnVetRules = `
node_prefix "" {
	policy = "write"
}
service_prefix "" {
	policy = "write"
}
session "test-node" {
	policy = "write"
}
`

func TestTxn_Apply_VetOperations(t *testing.T) {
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
	require.NoError(t, store.EnsureNode(1, &structs.Node{Node: "other-node", Address: "127.0.0.2"}))
	sessionID := "adf4238a-882b-9ddc-4a9d-5b6758e4159e"
	require.NoError(t, store.SessionCreate(2, &structs.Session{ID: sessionID, Node: "other-node"}))
	require.NoError(t, store.EnsureRegistration(3, &structs.RegisterRequest{
		Node:     "imported-node",
		Address:  "127.0.0.3",
		PeerName: "peer1",
	}))

	token := createTokenFull(t, codec, testTxnVetRules)

	apply := func(t *testing.T, token string, ops structs.TxnOps) structs.TxnResponse {
		t.Helper()
		arg := structs.TxnRequest{
			Datacenter:   "dc1",
			Ops:          ops,
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out structs.TxnResponse
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Txn.Apply", &arg, &out))
		return out
	}
	sessionExists := func(t *testing.T) bool {
		t.Helper()
		_, sess, err := store.SessionGet(nil, sessionID, nil)
		require.NoError(t, err)
		return sess != nil
	}

	t.Run("session delete needs session write on the stored node", func(t *testing.T) {
		// CVE-2026-19016. The request names a node that the token can
		// write, but the stored session is on a different node.
		out := apply(t, token.SecretID, structs.TxnOps{{
			Session: &structs.TxnSessionOp{
				Verb:    api.SessionDelete,
				Session: structs.Session{ID: sessionID, Node: "test-node"},
			},
		}})
		require.Len(t, out.Errors, 1)
		require.Contains(t, out.Errors[0].What, "Permission denied")
		require.True(t, sessionExists(t))
	})

	t.Run("intention operation from a client", func(t *testing.T) {
		// CVE-2026-135265. A nil intention stopped each server.
		out := apply(t, "root", structs.TxnOps{{
			//nolint:staticcheck // The test sends the deprecated operation to check that the server rejects it.
			Intention: &structs.TxnIntentionOp{Op: structs.IntentionOpDelete},
		}})
		require.Len(t, out.Errors, 1)
		require.Contains(t, out.Errors[0].What, "internal to the server")
		require.True(t, s1.IsLeader())
	})

	t.Run("delete of peer-imported node", func(t *testing.T) {
		// CVE-2026-135251. A management token also gets the error.
		out := apply(t, "root", structs.TxnOps{{
			Node: &structs.TxnNodeOp{
				Verb: api.NodeDelete,
				Node: structs.Node{Node: "imported-node", PeerName: "peer1"},
			},
		}})
		require.Len(t, out.Errors, 1)
		require.Contains(t, out.Errors[0].What, errTxnPeerWrite.Error())
		_, node, err := store.GetNode("imported-node", nil, "peer1")
		require.NoError(t, err)
		require.NotNil(t, node)
	})

	t.Run("write of peer-imported service and check", func(t *testing.T) {
		out := apply(t, "root", structs.TxnOps{
			{Service: &structs.TxnServiceOp{
				Verb:    api.ServiceSet,
				Node:    "imported-node",
				Service: structs.NodeService{ID: "web", Service: "web", PeerName: "peer1"},
			}},
			{Check: &structs.TxnCheckOp{
				Verb:  api.CheckDelete,
				Check: structs.HealthCheck{Node: "imported-node", CheckID: types.CheckID("c"), PeerName: "peer1"},
			}},
		})
		require.Len(t, out.Errors, 2)
		for _, txnErr := range out.Errors {
			require.Contains(t, txnErr.What, errTxnPeerWrite.Error())
		}
	})

	t.Run("management token deletes the session", func(t *testing.T) {
		out := apply(t, "root", structs.TxnOps{{
			Session: &structs.TxnSessionOp{
				Verb:    api.SessionDelete,
				Session: structs.Session{ID: sessionID},
			},
		}})
		require.Empty(t, out.Errors)
		require.False(t, sessionExists(t))
	})
}
