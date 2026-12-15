// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil"
	snapshotarchive "github.com/infrashift/openmiso/snapshot"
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

	_, ns, err := fsm.state.NamespaceGet(nil, "", "team-a")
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

	_, ns, err = fsm.state.NamespaceGet(nil, "", "team-a")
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

	idx, list, err := fsm2.state.NamespaceList(nil, "")
	require.NoError(t, err)
	require.Equal(t, uint64(4), idx)
	names := make([]string, 0, len(list))
	for _, ns := range list {
		names = append(names, ns.Name)
	}
	require.Equal(t, []string{"default", "team-a", "team-b"}, names)
	require.Equal(t, map[string]string{"k": "v"}, list[2].Meta)
}

// TestFSM_RestoreSnapshotBeforePhase7 restores a snapshot of upstream
// Consul, made before OpenMiso had namespaces. Each object must be in the
// default namespace, and the state must have no namespace row (ADR-0024).
func TestFSM_RestoreSnapshotBeforePhase7(t *testing.T) {
	t.Parallel()
	in, err := os.Open(filepath.Join("..", "..", "..", "command", "snapshot", "inspect", "testdata", "backupWithKV.snap"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, in.Close()) })

	logger := testutil.Logger(t)
	stateFile, _, err := snapshotarchive.Read(logger, in)
	require.NoError(t, err)
	// Restore closes the file.
	t.Cleanup(func() { require.NoError(t, os.Remove(stateFile.Name())) })

	fsm := NewFromDeps(Deps{Logger: logger, NewStateStore: func() *state.Store { return state.NewStateStore(nil) }})
	require.NoError(t, fsm.Restore(stateFile))
	st := fsm.State()

	_, namespaces, err := st.NamespaceList(nil, "")
	require.NoError(t, err)
	require.Len(t, namespaces, 1)
	require.Equal(t, "default", namespaces[0].Name)

	_, partitions, err := st.PartitionList(nil)
	require.NoError(t, err)
	require.Len(t, partitions, 1)
	require.Equal(t, "default", partitions[0].Name)
	_, nodes, err := st.Nodes(nil, structs.NodeEnterpriseMetaInDefaultPartition(), "")
	require.NoError(t, err)
	require.NotEmpty(t, nodes, "the snapshot has nodes")
	for _, n := range nodes {
		require.Equal(t, "default", n.PartitionOrDefault(), n.Node)
	}

	wildcard := structs.WildcardEnterpriseMetaInDefaultPartition()
	// A KV query cannot use the wildcard namespace. Only the default
	// namespace exists, so the KV entries are in it.
	_, entries, err := st.KVSList(nil, "", structs.DefaultEnterpriseMetaInDefaultPartition())
	require.NoError(t, err)
	require.NotEmpty(t, entries, "the snapshot has KV entries")
	_, services, err := st.ServiceDump(nil, "", false, wildcard, "")
	require.NoError(t, err)
	require.NotEmpty(t, services, "the snapshot has services")
	for _, svc := range services {
		require.True(t, svc.Service.InDefaultNamespace() && svc.Service.InDefaultPartition(), svc.Service.ID)
	}
	_, tokens, err := st.ACLTokenListWithParameters(nil, &state.ACLTokenListParameters{Local: true, Global: true, EnterpriseMeta: wildcard})
	require.NoError(t, err)
	for _, tok := range tokens {
		require.True(t, tok.InDefaultNamespace() && tok.InDefaultPartition(), tok.AccessorID)
	}
}
