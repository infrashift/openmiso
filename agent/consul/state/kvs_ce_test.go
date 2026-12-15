// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func testIndexerTableKVs() map[string]indexerTestCase {
	return map[string]indexerTestCase{
		indexID: {
			read: indexValue{
				source:   Query{Value: "TheKey"},
				expected: []byte("default\x00default\x00TheKey\x00"),
			},
			write: indexValue{
				source:   &structs.DirEntry{Key: "TheKey"},
				expected: []byte("default\x00default\x00TheKey\x00"),
			},
			prefix: []indexValue{
				{
					source:   "indexString",
					expected: []byte("indexString"),
				},
				{
					source:   acl.EnterpriseMeta{},
					expected: nil,
				},
				{
					source:   Query{Value: "TheKey"},
					expected: []byte("default\x00default\x00TheKey"),
				},
				{
					source:   Query{Value: "TheKey", EnterpriseMeta: acl.EnterpriseMeta{Namespace: "Team-A"}},
					expected: []byte("default\x00team-a\x00TheKey"),
				},
			},
		},
	}
}

func testIndexerTableTombstones() map[string]indexerTestCase {
	return map[string]indexerTestCase{
		indexID: {
			read: indexValue{
				source:   Query{Value: "TheKey"},
				expected: []byte("default\x00default\x00TheKey\x00"),
			},
			write: indexValue{
				source:   &Tombstone{Key: "TheKey"},
				expected: []byte("default\x00default\x00TheKey\x00"),
			},
			prefix: []indexValue{
				{
					source:   "indexString",
					expected: []byte("indexString"),
				},
				{
					source:   acl.EnterpriseMeta{},
					expected: nil,
				},
				{
					source:   Query{Value: "TheKey"},
					expected: []byte("default\x00default\x00TheKey"),
				},
				{
					source:   Query{Value: "TheKey", EnterpriseMeta: acl.EnterpriseMeta{Namespace: "Team-A"}},
					expected: []byte("default\x00team-a\x00TheKey"),
				},
			},
		},
	}
}
