// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func TestFSM_PartitionUpsertDelete(t *testing.T) {
	t.Parallel()
	fsm := newNamespaceTestFSM(t)

	buf, err := structs.Encode(structs.PartitionUpsertRequestType, &structs.PartitionUpsertRequest{
		Partition: structs.Partition{Name: "team-a", Description: "a", DisableGossip: true},
	})
	require.NoError(t, err)
	require.Nil(t, fsm.Apply(makeLog(buf)))

	_, p, err := fsm.state.PartitionGet(nil, "team-a")
	require.NoError(t, err)
	require.Equal(t, "a", p.Description)
	require.True(t, p.DisableGossip)

	buf, err = structs.Encode(structs.PartitionUpsertRequestType, &structs.PartitionUpsertRequest{
		Partition: structs.Partition{Name: "bad name"},
	})
	require.NoError(t, err)
	resp, ok := fsm.Apply(makeLog(buf)).(error)
	require.True(t, ok)
	require.ErrorContains(t, resp, "invalid partition name")

	buf, err = structs.Encode(structs.PartitionDeleteRequestType, &structs.PartitionDeleteRequest{Name: "team-a"})
	require.NoError(t, err)
	require.Nil(t, fsm.Apply(makeLog(buf)))

	_, p, err = fsm.state.PartitionGet(nil, "team-a")
	require.NoError(t, err)
	require.Nil(t, p)
}

func TestFSM_PartitionSnapshotRestore(t *testing.T) {
	t.Parallel()
	fsm := newNamespaceTestFSM(t)
	require.NoError(t, fsm.state.PartitionSet(3, &structs.Partition{Name: "team-a"}))
	require.NoError(t, fsm.state.PartitionSet(4, &structs.Partition{Name: "team-b", DisableGossip: true}))
	require.NoError(t, fsm.state.NamespaceSet(5, &structs.Namespace{Name: "ns-a"}))

	snap, err := fsm.Snapshot()
	require.NoError(t, err)
	defer snap.Release()
	sink := &MockSink{bytes.NewBuffer(nil), false}
	require.NoError(t, snap.Persist(sink))

	fsm2 := newNamespaceTestFSM(t)
	require.NoError(t, fsm2.Restore(sink))

	idx, list, err := fsm2.state.PartitionList(nil)
	require.NoError(t, err)
	require.Equal(t, uint64(4), idx)
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	require.Equal(t, []string{"default", "team-a", "team-b"}, names)
	require.True(t, list[2].DisableGossip)

	_, ns, err := fsm2.state.NamespaceGet(nil, "", "ns-a")
	require.NoError(t, err)
	require.NotNil(t, ns, "the namespaces come back after the partitions")
}
