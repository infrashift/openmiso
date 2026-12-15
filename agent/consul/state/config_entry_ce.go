// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
)

// indexFromConfigEntryKindName gives the key of a config entry query. The
// key of one entry ends with the namespace (ADR-0024). A query for a kind
// has no namespace part, so getConfigEntryKindsWithTxn filters the result.
func indexFromConfigEntryKindName(arg interface{}) ([]byte, error) {
	var b indexBuilder

	switch n := arg.(type) {
	case *acl.EnterpriseMeta:
		return nil, nil
	case acl.EnterpriseMeta:
		return b.Bytes(), nil
	case ConfigEntryKindQuery:
		b.String(strings.ToLower(n.Kind))
		return b.Bytes(), nil
	case configentry.KindName:
		b.String(strings.ToLower(n.Kind))
		b.String(strings.ToLower(n.Name))
		addTenancy(&b, n.PartitionOrDefault(), n.NamespaceOrDefault())
		return b.Bytes(), nil
	}

	return nil, fmt.Errorf("invalid type for ConfigEntryKindName query: %T", arg)
}

// validateConfigEntryEnterprise gives an error when the namespace of the
// entry cannot accept a write (ADR-0024).
func validateConfigEntryEnterprise(tx ReadTxn, conf structs.ConfigEntry) error {
	return namespaceWriteCheckTxn(tx, conf.GetEnterpriseMeta())
}

// getAllConfigEntriesWithTxn gives the config entries of each kind in the
// namespace of entMeta.
func getAllConfigEntriesWithTxn(tx ReadTxn, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableConfigEntries, indexID)
	if err != nil {
		return nil, err
	}
	return configEntriesInNamespace(iter, entMeta), nil
}

// getAllConfigEntriesByKindWithTxn gives the config entries of a kind in
// each namespace.
func getAllConfigEntriesByKindWithTxn(tx ReadTxn, kind string) (memdb.ResultIterator, error) {
	return getConfigEntryKindsWithTxn(tx, kind, acl.WildcardEnterpriseMeta())
}

// getConfigEntryKindsWithTxn gives the config entries of a kind in the
// namespace of entMeta.
func getConfigEntryKindsWithTxn(tx ReadTxn, kind string, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableConfigEntries, indexID+"_prefix", ConfigEntryKindQuery{Kind: kind})
	if err != nil {
		return nil, err
	}
	return configEntriesInNamespace(iter, entMeta), nil
}

// configEntriesInNamespace gives an iterator that keeps only the config
// entries in the partition and the namespace of entMeta. A wildcard keeps
// each value of its part.
func configEntriesInNamespace(iter memdb.ResultIterator, entMeta *acl.EnterpriseMeta) memdb.ResultIterator {
	partition := strings.ToLower(entMeta.PartitionOrDefault())
	ns := strings.ToLower(entMeta.NamespaceOrDefault())
	if partition == acl.WildcardPartitionName && ns == acl.WildcardName {
		return iter
	}
	return memdb.NewFilterIterator(iter, func(raw interface{}) bool {
		meta := asType[structs.ConfigEntry](raw).GetEnterpriseMeta()
		if partition != acl.WildcardPartitionName && strings.ToLower(meta.PartitionOrDefault()) != partition {
			return true
		}
		return ns != acl.WildcardName && strings.ToLower(meta.NamespaceOrDefault()) != ns
	})
}

// configIntentionsConvertToList gives the intentions of the
// service-intentions config entries of the iterator. Each entry is the
// destination of its intentions, so the list keeps the entries in the
// namespace of entMeta.
func configIntentionsConvertToList(iter memdb.ResultIterator, entMeta *acl.EnterpriseMeta) structs.Intentions {
	var results structs.Intentions
	entries := configEntriesInNamespace(iter, entMeta)
	for v := entries.Next(); v != nil; v = entries.Next() {
		entry := asType[*structs.ServiceIntentionsConfigEntry](v)
		for _, src := range entry.Sources {
			results = append(results, entry.ToIntention(src))
		}
	}
	return results
}

// readSourceSamenessIntentionsFromConfigEntriesForServiceTxn adds the
// intentions with a sameness group source. It adds none.
// TODO(ADR-0013): Phase 7 adds the sameness groups.
func readSourceSamenessIntentionsFromConfigEntriesForServiceTxn(
	_ ReadTxn,
	_ memdb.WatchSet,
	_ string,
	_ *acl.EnterpriseMeta,
	results structs.Intentions,
	_ structs.IntentionTargetType,
) (structs.Intentions, error) {
	return results, nil
}
