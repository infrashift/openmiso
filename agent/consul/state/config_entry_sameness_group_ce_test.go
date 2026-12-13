// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func TestSamenessGroupDefaultIndex_IsAMultiIndexer(t *testing.T) {
	var idx interface{} = &SamenessGroupDefaultIndex{}
	_, ok := idx.(memdb.MultiIndexer)
	require.True(t, ok)
	_, ok = idx.(memdb.Indexer)
	require.True(t, ok)
}

func TestStore_SamenessGroup_checkSamenessGroup(t *testing.T) {
	s := testStateStore(t)
	err := s.EnsureConfigEntry(0, &structs.SamenessGroupConfigEntry{
		Name: "sg1",
	})
	require.ErrorContains(t, err, "sameness-groups are an enterprise-only feature")
}
