// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"
	"time"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func TestStore_PartitionDefaultWithoutRow(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	for _, name := range []string{"", "default", "DEFAULT"} {
		idx, p, err := s.PartitionGet(nil, name)
		require.NoError(t, err)
		require.Equal(t, uint64(0), idx)
		require.Equal(t, structs.DefaultPartition(), p, name)
	}

	_, list, err := s.PartitionList(nil)
	require.NoError(t, err)
	require.Equal(t, []*structs.Partition{structs.DefaultPartition()}, list)

	_, p, err := s.PartitionGet(nil, "team-a")
	require.NoError(t, err)
	require.Nil(t, p)
}

func TestStore_PartitionSetGetList(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	in := &structs.Partition{Name: "Team-B", Description: "b", DisableGossip: true}
	require.NoError(t, s.PartitionSet(5, in))
	require.Equal(t, "Team-B", in.Name, "the store keeps a copy")

	require.NoError(t, s.PartitionSet(6, &structs.Partition{Name: "alpha"}))
	require.NoError(t, s.PartitionSet(7, &structs.Partition{Name: "team-b", Description: "new"}))

	idx, got, err := s.PartitionGet(nil, "TEAM-B")
	require.NoError(t, err)
	require.Equal(t, uint64(7), idx)
	require.Equal(t, "team-b", got.Name)
	require.Equal(t, "new", got.Description)
	require.False(t, got.DisableGossip, "an update replaces the definition")
	require.Equal(t, structs.RaftIndex{CreateIndex: 5, ModifyIndex: 7}, got.RaftIndex)

	_, list, err := s.PartitionList(nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	require.Equal(t, []string{"alpha", "default", "team-b"}, names)
}

func TestStore_PartitionSetInvalid(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	for _, name := range []string{"", "*", "-a", "a_b", "with space"} {
		err := s.PartitionSet(1, &structs.Partition{Name: name})
		require.ErrorIs(t, err, acl.ErrInvalidPartitionName, name)
	}

	now := time.Now()
	require.ErrorContains(t, s.PartitionSet(1, &structs.Partition{Name: "default", DeletedAt: &now}), "cannot delete")
	require.ErrorContains(t, s.PartitionSet(1, &structs.Partition{Name: "default", DisableGossip: true}), "cannot disable")
	require.ErrorContains(t, s.PartitionDelete(1, "default"), "cannot delete")
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "default", Description: "changed"}))
}

func TestStore_PartitionDeletedCannotReturn(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	now := time.Now()
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "a"}))
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "a", DeletedAt: &now}))

	later := now.Add(time.Second)
	require.NoError(t, s.PartitionSet(3, &structs.Partition{Name: "a", DeletedAt: &later}),
		"a new delete time is allowed")
	require.ErrorIs(t, s.PartitionSet(4, &structs.Partition{Name: "a"}), acl.ErrPartitionBeingDeleted)

	require.NoError(t, s.PartitionDelete(5, "a"))
	_, p, err := s.PartitionGet(nil, "a")
	require.NoError(t, err)
	require.Nil(t, p)
	require.NoError(t, s.PartitionDelete(6, "a"), "a delete of a missing partition does nothing")
}

func TestStore_PartitionWatch(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	ws := memdb.NewWatchSet()
	_, _, err := s.PartitionGet(ws, "team-a")
	require.NoError(t, err)
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "team-a"}))
	require.True(t, watchFired(ws))
}
