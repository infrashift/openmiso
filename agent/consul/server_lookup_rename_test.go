// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/raft"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/metadata"
)

// TestServerLookup_LateRemoveOfOldName checks a server that joined again with
// a new name and the same ID and address. A late remove for the old name must
// not remove it.
func TestServerLookup_LateRemoveOfOldName(t *testing.T) {
	t.Parallel()

	lookup := NewServerLookup()
	addr := &testAddr{"10.0.0.1:8300"}
	old := &metadata.Server{Name: "server-a.dc1", ID: "id-1", Addr: addr}
	renamed := &metadata.Server{Name: "server-b.dc1", ID: "id-1", Addr: addr}

	lookup.AddServer(old)
	lookup.AddServer(renamed)
	lookup.RemoveServer(old)

	got, err := lookup.ServerAddr(raft.ServerID("id-1"))
	require.NoError(t, err)
	require.Equal(t, raft.ServerAddress("10.0.0.1:8300"), got)
	require.Equal(t, renamed, lookup.Server(raft.ServerAddress("10.0.0.1:8300")))

	lookup.RemoveServer(renamed)
	require.Nil(t, lookup.Server(raft.ServerAddress("10.0.0.1:8300")))
	_, err = lookup.ServerAddr(raft.ServerID("id-1"))
	require.Error(t, err)
}
