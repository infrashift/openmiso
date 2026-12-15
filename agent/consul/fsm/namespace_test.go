// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func newNamespaceTestFSM(t *testing.T) *FSM {
	return NewFromDeps(Deps{
		Logger: testutil.Logger(t),
		NewStateStore: func() *state.Store {
			return state.NewStateStore(nil)
		},
	})
}

func TestFSM_NamespaceUpsertDelete(t *testing.T) {
	fsm := newNamespaceTestFSM(t)

	buf, err := structs.Encode(structs.NamespaceUpsertRequestType, &structs.NamespaceUpsertRequest{
		Namespace: structs.Namespace{Name: "team-a", Description: "a"},
	})
	require.NoError(t, err)
	require.Nil(t, fsm.Apply(makeLog(buf)))

	_, ns, err := fsm.state.NamespaceGet(nil, "team-a")
	require.NoError(t, err)
	require.Equal(t, "a", ns.Description)

	buf, err = structs.Encode(structs.NamespaceUpsertRequestType, &structs.NamespaceUpsertRequest{
		Namespace: structs.Namespace{Name: "bad name"},
	})
	require.NoError(t, err)
	resp, ok := fsm.Apply(makeLog(buf)).(error)
	require.True(t, ok)
	require.ErrorContains(t, resp, "invalid namespace name")

	buf, err = structs.Encode(structs.NamespaceDeleteRequestType, &structs.NamespaceDeleteRequest{Name: "team-a"})
	require.NoError(t, err)
	require.Nil(t, fsm.Apply(makeLog(buf)))

	_, ns, err = fsm.state.NamespaceGet(nil, "team-a")
	require.NoError(t, err)
	require.Nil(t, ns)
}

func TestFSM_NamespaceSnapshotRestore(t *testing.T) {
	fsm := newNamespaceTestFSM(t)
	require.NoError(t, fsm.state.NamespaceSet(3, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, fsm.state.NamespaceSet(4, &structs.Namespace{Name: "team-b", Meta: map[string]string{"k": "v"}}))

	snap, err := fsm.Snapshot()
	require.NoError(t, err)
	defer snap.Release()
	sink := &MockSink{bytes.NewBuffer(nil), false}
	require.NoError(t, snap.Persist(sink))

	fsm2 := newNamespaceTestFSM(t)
	require.NoError(t, fsm2.Restore(sink))

	idx, list, err := fsm2.state.NamespaceList(nil)
	require.NoError(t, err)
	require.Equal(t, uint64(4), idx)
	names := make([]string, 0, len(list))
	for _, ns := range list {
		names = append(names, ns.Name)
	}
	require.Equal(t, []string{"default", "team-a", "team-b"}, names)
	require.Equal(t, map[string]string{"k": "v"}, list[2].Meta)
}
