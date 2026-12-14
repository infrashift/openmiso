// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPI_OperatorRaftGetConfiguration(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)

	operator := c.Operator()
	out, err := operator.RaftGetConfiguration(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(out.Servers) != 1 ||
		!out.Servers[0].Leader ||
		!out.Servers[0].Voter {
		t.Fatalf("bad: %v", out)
	}
}

func TestAPI_OperatorRaftRemovePeerByAddress(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)

	// If we get this error, it proves we sent the address all the way
	// through.
	operator := c.Operator()
	err := operator.RaftRemovePeerByAddress("nope", nil)
	if err == nil || !strings.Contains(err.Error(),
		"address \"nope\" was not found in the Raft configuration") {
		t.Fatalf("err: %v", err)
	}
}

func TestAPI_OperatorRaftLeaderTransfer(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)

	// If we get this error, it proves we sent the address all the way
	// through.
	operator := c.Operator()
	transfer, err := operator.RaftLeaderTransfer(nil)
	if err == nil || !strings.Contains(err.Error(),
		"cannot find peer") {
		t.Fatalf("err: %v", err)
	}
	if transfer != nil {
		t.Fatalf("err:%v", transfer)
	}
}

// TestAPI_OperatorRaftLeaderTransferToID makes sure that the client sends the
// ID. The server knows no server with the ID "nope", and its error names it.
func TestAPI_OperatorRaftLeaderTransferToID(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)

	transfer, err := c.Operator().RaftLeaderTransferToID("nope", nil)
	require.ErrorContains(t, err, "server id nope")
	require.Nil(t, transfer)
}
