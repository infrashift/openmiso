// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func TestSingleValueID_Implementations(t *testing.T) {
	for _, v := range []interface{}{
		&structs.DirEntry{},
		&Tombstone{},
		&Query{},
		&structs.Session{},
	} {
		_, ok := v.(singleValueID)
		require.True(t, ok, "%T is not a singleValueID", v)
	}
}

func TestNodeIdentifier_Implementations(t *testing.T) {
	for _, v := range []interface{}{
		&structs.HealthCheck{},
		&structs.ServiceNode{},
	} {
		_, ok := v.(nodeIdentifier)
		require.True(t, ok, "%T is not a nodeIdentifier", v)
	}
}

func TestIntentionIndexes_AreMultiIndexers(t *testing.T) {
	for _, v := range []interface{}{
		&ServiceIntentionLegacyIDIndex{},
		&SamenessGroupMemberIndex{},
		&ServiceIntentionSourceSamenessGroupIndex{},
		&ServiceIntentionSourceIndex{},
	} {
		_, ok := v.(memdb.MultiIndexer)
		require.True(t, ok, "%T is not a memdb.MultiIndexer", v)
	}
}

func TestIndexBuilder_Time(t *testing.T) {
	cases := map[string]struct {
		in   time.Time
		want uint64
	}{
		"after 1970":  {in: time.Unix(1700000000, 0), want: 1700000000},
		"at 1970":     {in: time.Unix(0, 0), want: 0},
		"before 1970": {in: time.Unix(-5, 0), want: 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var b indexBuilder
			b.Time(tc.in)
			got := b.Bytes()
			require.Len(t, got, 8)
			require.Equal(t, tc.want, binary.BigEndian.Uint64(got))
		})
	}
}
