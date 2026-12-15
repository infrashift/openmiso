// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// kvsIndexer gives the ID indexer of the KV table.
func kvsIndexer() indexerSingleWithPrefix[singleValueID, singleValueID, any] {
	return indexerSingleWithPrefix[singleValueID, singleValueID, any]{
		readIndex:   indexFromIDValue,
		writeIndex:  indexFromIDValue,
		prefixIndex: prefixIndexForIDValue,
	}
}

// prefixIndexForIDValue gives the prefix key of a KV query. The key has the
// partition and the namespace, each with a null terminator. Then it has the
// prefix of the KV key without a terminator. A KV query cannot use a wildcard, because the
// partition and the namespace come first in the key (ADR-0024, ADR-0025).
func prefixIndexForIDValue(arg interface{}) ([]byte, error) {
	switch v := arg.(type) {
	// DeletePrefix gives a string from kvsPrefixKey. Use it as it is.
	case string:
		return []byte(v), nil
	case acl.EnterpriseMeta:
		return nil, nil
	case singleValueID:
		partition := strings.ToLower(v.PartitionOrDefault())
		if partition == acl.WildcardPartitionName {
			return nil, fmt.Errorf("a KV query cannot use the wildcard partition")
		}
		ns := strings.ToLower(v.NamespaceOrDefault())
		if ns == acl.WildcardName {
			return nil, fmt.Errorf("a KV query cannot use the wildcard namespace")
		}
		var b indexBuilder
		b.String(partition)
		b.String(ns)
		b.Raw([]byte(v.IDValue()))
		return b.Bytes(), nil
	}
	return nil, fmt.Errorf("unexpected type %T for singleValueID prefix index", arg)
}

// insertKVTxn adds a KV entry and sets the KV index. When updateMax is
// true, the index only goes up.
func insertKVTxn(tx WriteTxn, entry *structs.DirEntry, updateMax, _ bool) error {
	if err := tx.Insert(tableKVs, entry); err != nil {
		return err
	}

	if updateMax {
		if err := indexUpdateMaxTxn(tx, entry.ModifyIndex, tableKVs); err != nil {
			return fmt.Errorf("failed updating kvs index: %w", err)
		}
		return nil
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableKVs, entry.ModifyIndex}); err != nil {
		return fmt.Errorf("failed updating kvs index: %w", err)
	}
	return nil
}

// kvsListEntriesTxn gives the KV entries with the prefix and the highest
// ModifyIndex of the entries.
func kvsListEntriesTxn(tx ReadTxn, ws memdb.WatchSet, prefix string, entMeta acl.EnterpriseMeta) (uint64, structs.DirEntries, error) {
	var ents structs.DirEntries
	var lindex uint64

	entries, err := tx.Get(tableKVs, indexID+"_prefix", Query{Value: prefix, EnterpriseMeta: entMeta})
	if err != nil {
		return 0, nil, fmt.Errorf("failed kvs lookup: %w", err)
	}
	ws.Add(entries.WatchCh())

	for raw := entries.Next(); raw != nil; raw = entries.Next() {
		e := asType[*structs.DirEntry](raw)
		ents = append(ents, e)
		if e.ModifyIndex > lindex {
			lindex = e.ModifyIndex
		}
	}
	return lindex, ents, nil
}

// kvsDeleteTreeTxn deletes each KV entry with the prefix, in the
// transaction tx. It adds one tombstone for the prefix.
func (s *Store) kvsDeleteTreeTxn(tx WriteTxn, idx uint64, prefix string, entMeta *acl.EnterpriseMeta) error {
	deleted, err := tx.DeletePrefix(tableKVs, indexID+"_prefix", kvsPrefixKey(prefix, entMeta))
	if err != nil {
		return fmt.Errorf("failed recursive deleting kvs entry: %w", err)
	}
	if !deleted {
		return nil
	}

	// An empty prefix deletes the full tree and gets no tombstone. The
	// watchers of the keys then see the index of the tree.
	if prefix != "" {
		if err := s.kvsGraveyard.InsertTxn(tx, prefix, idx, entMeta); err != nil {
			return fmt.Errorf("failed adding to graveyard: %w", err)
		}
	}

	if err := tx.Insert(tableIndex, &IndexEntry{"kvs", idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// kvsMaxIndex gives the highest index of the KV and the tombstone tables.
func kvsMaxIndex(tx ReadTxn, _ acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, "kvs", "tombstones")
}

// kvsDeleteWithEntry deletes a KV entry and sets the KV index.
func kvsDeleteWithEntry(tx WriteTxn, entry *structs.DirEntry, idx uint64) error {
	if err := tx.Delete(tableKVs, entry); err != nil {
		return fmt.Errorf("failed deleting kvs entry: %w", err)
	}

	if err := tx.Insert(tableIndex, &IndexEntry{tableKVs, idx}); err != nil {
		return fmt.Errorf("failed updating kvs index: %w", err)
	}

	return nil
}
