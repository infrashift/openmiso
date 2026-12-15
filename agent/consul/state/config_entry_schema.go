// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableConfigEntries = "config-entries"

	indexLink                 = "link"
	indexIntentionLegacyID    = "intention-legacy-id"
	indexSource               = "intention-source"
	indexSourceSamenessGroup  = "intention-source-sameness-group"
	indexSamenessGroupMember  = "sameness-group-member"
	indexSamenessGroupDefault = "sameness-group-default-for-failover"
)

// configTableSchema gives the table schema of the config entries.
func configTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableConfigEntries,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[any, structs.ConfigEntry, any]{
					readIndex:   indexFromConfigEntryKindName,
					writeIndex:  indexFromConfigEntry,
					prefixIndex: indexFromConfigEntryKindName,
				},
			},
			indexLink: {
				Name:         indexLink,
				AllowMissing: true,
				Unique:       false,
				Indexer:      &ConfigEntryLinkIndex{},
			},
			indexIntentionLegacyID: {
				Name:         indexIntentionLegacyID,
				AllowMissing: true,
				Unique:       true,
				Indexer:      &ServiceIntentionLegacyIDIndex{},
			},
			indexSource: {
				Name:         indexSource,
				AllowMissing: true,
				Unique:       false,
				Indexer:      &ServiceIntentionSourceIndex{},
			},
			indexSourceSamenessGroup: {
				Name:         indexSourceSamenessGroup,
				AllowMissing: true,
				Unique:       false,
				Indexer:      &ServiceIntentionSourceSamenessGroupIndex{},
			},
			indexSamenessGroupMember: {
				Name:         indexSamenessGroupMember,
				AllowMissing: true,
				Unique:       false,
				Indexer:      &SamenessGroupMemberIndex{},
			},
			indexSamenessGroupDefault: {
				Name:         indexSamenessGroupDefault,
				AllowMissing: true,
				Unique:       true,
				Indexer:      &SamenessGroupDefaultIndex{},
			},
		},
	}
}

// indexFromConfigEntry gives the index key of the kind and the name of an
// entry.
func indexFromConfigEntry(c structs.ConfigEntry) ([]byte, error) {
	if c.GetName() == "" || c.GetKind() == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(c.GetKind()))
	b.String(strings.ToLower(c.GetName()))
	addTenancy(&b, c.GetEnterpriseMeta().PartitionOrDefault(), c.GetEnterpriseMeta().NamespaceOrDefault())
	return b.Bytes(), nil
}
