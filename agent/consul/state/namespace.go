// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"slices"
	"strings"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

const tableNamespaces = "namespaces"

// namespacesTableSchema gives the table schema of the namespaces (ADR-0024).
// The key is the partition and the name, because each partition has its own
// namespaces (ADR-0025). The table has no row for the default namespace of
// a partition until a write changes it. A read gives the built-in
// definition when the row is not there.
func namespacesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableNamespaces,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *structs.Namespace, Query]{
					readIndex:   indexFromNamespaceQuery,
					writeIndex:  indexFromNamespace,
					prefixIndex: prefixIndexFromNamespaceQuery,
				},
			},
		},
	}
}

// namespaceQuery gives the read argument of the namespace name in a
// partition.
func namespaceQuery(partition, name string) Query {
	return Query{Value: name, EnterpriseMeta: acl.EnterpriseMeta{Partition: partition}}
}

// indexFromNamespaceQuery gives the key of a namespace: the partition and
// the name, in lowercase. "" is the default partition.
func indexFromNamespaceQuery(q Query) ([]byte, error) {
	var b indexBuilder
	b.String(strings.ToLower(acl.PartitionOrDefault(q.Partition)))
	b.String(strings.ToLower(q.Value))
	return b.Bytes(), nil
}

// indexFromNamespace gives the key of a namespace row.
func indexFromNamespace(ns *structs.Namespace) ([]byte, error) {
	return indexFromNamespaceQuery(namespaceQuery(ns.Partition, ns.Name))
}

// prefixIndexFromNamespaceQuery gives the key prefix of the namespaces of a
// partition. The wildcard partition gives no prefix, so a read gets each
// namespace.
func prefixIndexFromNamespaceQuery(q Query) ([]byte, error) {
	if q.Partition == acl.WildcardPartitionName {
		return nil, nil
	}
	var b indexBuilder
	b.String(strings.ToLower(acl.PartitionOrDefault(q.Partition)))
	return b.Bytes(), nil
}

// Namespaces gives the namespace rows of the snapshot.
func (s *Snapshot) Namespaces() ([]*structs.Namespace, error) {
	iter, err := s.tx.Get(tableNamespaces, indexID)
	if err != nil {
		return nil, err
	}
	var ret []*structs.Namespace
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ret = append(ret, asType[*structs.Namespace](raw))
	}
	return ret, nil
}

// Namespace adds a namespace row from a snapshot.
func (s *Restore) Namespace(ns *structs.Namespace) error {
	if err := s.tx.Insert(tableNamespaces, ns); err != nil {
		return fmt.Errorf("failed restoring namespace: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, ns.ModifyIndex, tableNamespaces); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// NamespaceSet adds or replaces a namespace. A namespace with a delete
// request cannot change, except to get a new DeletedAt value.
func (s *Store) NamespaceSet(idx uint64, ns *structs.Namespace) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := namespaceSetTxn(tx, idx, ns); err != nil {
		return err
	}
	return tx.Commit()
}

// namespaceSetTxn adds or replaces a namespace in the transaction tx. It
// stores a copy, so the caller can change ns after the call.
func namespaceSetTxn(tx WriteTxn, idx uint64, ns *structs.Namespace) error {
	assert.That(ns != nil, "a namespace write has a definition")
	stored := ns.Clone()
	stored.Normalize()
	if err := stored.Verify(); err != nil {
		return err
	}

	if !stored.IsDeleted() {
		if err := partitionWriteCheckTxn(tx, stored.Partition); err != nil {
			return err
		}
	}
	existing, err := tx.First(tableNamespaces, indexID, namespaceQuery(stored.Partition, stored.Name))
	if err != nil {
		return fmt.Errorf("failed namespace lookup: %w", err)
	}
	stored.CreateIndex = idx
	if existing != nil {
		prev := asType[*structs.Namespace](existing)
		if prev.IsDeleted() && !stored.IsDeleted() {
			return fmt.Errorf("%w: %q", acl.ErrNamespaceBeingDeleted, stored.Name)
		}
		stored.CreateIndex = prev.CreateIndex
	}
	if stored.IsDeleted() && stored.Name == acl.DefaultNamespaceName {
		return fmt.Errorf("cannot delete the namespace %q", acl.DefaultNamespaceName)
	}
	stored.ModifyIndex = idx

	if err := tx.Insert(tableNamespaces, stored); err != nil {
		return fmt.Errorf("failed inserting namespace: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableNamespaces, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// NamespaceDelete removes the row of a namespace in a partition. It does not
// remove the data of the namespace: the delete routine does that first
// (ADR-0024 step 5). A delete of a namespace that is not there does nothing.
func (s *Store) NamespaceDelete(idx uint64, partition, name string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	name = acl.NormalizeNamespace(name)
	if name == "" {
		return fmt.Errorf("cannot delete the namespace %q", acl.DefaultNamespaceName)
	}
	existing, err := tx.First(tableNamespaces, indexID, namespaceQuery(partition, name))
	if err != nil {
		return fmt.Errorf("failed namespace lookup: %w", err)
	}
	if existing == nil {
		return nil
	}
	if err := tx.Delete(tableNamespaces, existing); err != nil {
		return fmt.Errorf("failed deleting namespace: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableNamespaces, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return tx.Commit()
}

// NamespaceGet gives a namespace of a partition. For the default namespace
// without a row, it gives the built-in definition. For another namespace
// that is not there, it gives nil.
func (s *Store) NamespaceGet(ws memdb.WatchSet, partition, name string) (uint64, *structs.Namespace, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tableNamespaces)
	ns, err := namespaceGetTxn(tx, ws, partition, name)
	return idx, ns, err
}

// namespaceGetTxn gives a namespace in the transaction tx. See NamespaceGet.
func namespaceGetTxn(tx ReadTxn, ws memdb.WatchSet, partition, name string) (*structs.Namespace, error) {
	lookup := acl.NamespaceOrDefault(acl.NormalizeNamespace(name))
	watchCh, raw, err := tx.FirstWatch(tableNamespaces, indexID, namespaceQuery(partition, lookup))
	if err != nil {
		return nil, fmt.Errorf("failed namespace lookup: %w", err)
	}
	ws.Add(watchCh)
	if raw != nil {
		return asType[*structs.Namespace](raw), nil
	}
	if lookup == acl.DefaultNamespaceName {
		return structs.DefaultNamespaceInPartition(partition), nil
	}
	return nil, nil
}

// NamespaceList gives the namespaces of a partition in name order. The
// wildcard partition gives the namespaces of each partition, in partition
// order and then in name order. The list always has the default namespace of
// each partition that it covers.
func (s *Store) NamespaceList(ws memdb.WatchSet, partition string) (uint64, []*structs.Namespace, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tableNamespaces, tablePartitions)
	iter, err := tx.Get(tableNamespaces, indexID+"_prefix", namespaceQuery(partition, ""))
	if err != nil {
		return 0, nil, fmt.Errorf("failed namespace lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result []*structs.Namespace
	hasDefault := make(map[string]bool)
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ns := asType[*structs.Namespace](raw)
		if ns.Name == acl.DefaultNamespaceName {
			hasDefault[ns.Partition] = true
		}
		result = append(result, ns)
	}

	partitions := []string{acl.NormalizePartition(partition)}
	if partition == acl.WildcardPartitionName {
		partitions, err = partitionNamesTxn(tx, ws)
		if err != nil {
			return 0, nil, err
		}
	}
	for _, p := range partitions {
		if !hasDefault[p] {
			result = append(result, structs.DefaultNamespaceInPartition(p))
		}
	}
	slices.SortFunc(result, func(a, b *structs.Namespace) int {
		if c := strings.Compare(a.Partition, b.Partition); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return idx, result, nil
}

// namespaceWriteCheckTxn gives an error when a write cannot go into the
// partition or the namespace: it is not there, or it has a delete request.
// The default namespace of a partition accepts writes when the partition
// accepts them. See partitionWriteCheckTxn.
func namespaceWriteCheckTxn(tx ReadTxn, entMeta *acl.EnterpriseMeta) error {
	if err := partitionWriteCheckTxn(tx, entMeta.PartitionOrEmpty()); err != nil {
		return err
	}
	name := acl.NormalizeNamespace(entMeta.NamespaceOrEmpty())
	if name == "" {
		return nil
	}
	if name == acl.WildcardName {
		return fmt.Errorf("%w %q: a write cannot use the wildcard", acl.ErrInvalidNamespaceName, name)
	}
	ns, err := namespaceGetTxn(tx, nil, entMeta.PartitionOrEmpty(), name)
	if err != nil {
		return err
	}
	if ns == nil {
		return fmt.Errorf("%w: %q", acl.ErrNamespaceNotFound, name)
	}
	if ns.IsDeleted() {
		return fmt.Errorf("%w: %q", acl.ErrNamespaceBeingDeleted, name)
	}
	return nil
}
