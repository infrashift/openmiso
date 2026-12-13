// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/types"
)

// TestTxn_NodeCAS_KeepsWriteError checks that a node CAS gives the error of
// the write. Before the fix, the transaction read the node again and lost the
// error.
func TestTxn_NodeCAS_KeepsWriteError(t *testing.T) {
	s := testStateStore(t)
	idA := types.NodeID("00000000-0000-0000-0000-00000000000a")
	idC := types.NodeID("00000000-0000-0000-0000-00000000000c")
	require.NoError(t, s.EnsureNode(1, &structs.Node{ID: idA, Node: "foo", Address: "127.0.0.1"}))
	require.NoError(t, s.EnsureNode(2, &structs.Node{ID: idC, Node: "bar", Address: "127.0.0.3"}))
	require.NoError(t, s.EnsureCheck(3, &structs.HealthCheck{
		Node: "bar", CheckID: structs.SerfCheckID, Status: api.HealthPassing,
	}))

	// The index of "bar" matches, so the CAS writes. The write renames the
	// node with idA to "bar", but the healthy node with idC holds that name,
	// so the write fails.
	ops := structs.TxnOps{{Node: &structs.TxnNodeOp{
		Verb: api.NodeCAS,
		Node: structs.Node{ID: idA, Node: "bar", Address: "127.0.0.1", RaftIndex: structs.RaftIndex{ModifyIndex: 2}},
	}}}
	results, errs := s.TxnRW(4, ops)
	require.Nil(t, results)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].What, "reserved")
}

// TestTxn_CheckCAS_KeepsWriteError checks that a check CAS gives the error
// of the write. Before the fix, the transaction gave no result and no error.
func TestTxn_CheckCAS_KeepsWriteError(t *testing.T) {
	s := testStateStore(t)

	// The catalog does not have the node of the check, so the write fails.
	ops := structs.TxnOps{{Check: &structs.TxnCheckOp{
		Verb:  api.CheckCAS,
		Check: structs.HealthCheck{Node: "missing", CheckID: "c1", Name: "c1"},
	}}}
	results, errs := s.TxnRW(1, ops)
	require.Nil(t, results)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].What, "node registration")
}
