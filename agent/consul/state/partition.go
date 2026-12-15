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

const tablePartitions = "partitions"

// fieldName is the field of a row that holds its name. The namespace, the
// partition and the prepared query schemas index it.
const fieldName = "Name"

// partitionsTableSchema gives the table schema of the partitions (ADR-0025).
// The table has no row for the default partition until a write changes it.
// A read gives the built-in definition when the row is not there.
func partitionsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePartitions,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field:     fieldName,
					Lowercase: true,
				},
			},
		},
	}
}

// Partitions gives the partition rows of the snapshot.
func (s *Snapshot) Partitions() ([]*structs.Partition, error) {
	iter, err := s.tx.Get(tablePartitions, indexID)
	if err != nil {
		return nil, err
	}
	var ret []*structs.Partition
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ret = append(ret, asType[*structs.Partition](raw))
	}
	return ret, nil
}

// Partition adds a partition row from a snapshot.
func (s *Restore) Partition(p *structs.Partition) error {
	if err := s.tx.Insert(tablePartitions, p); err != nil {
		return fmt.Errorf("failed restoring partition: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, p.ModifyIndex, tablePartitions); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// PartitionSet adds or replaces a partition. A partition with a delete
// request cannot change, except to get a new DeletedAt value.
func (s *Store) PartitionSet(idx uint64, p *structs.Partition) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := partitionSetTxn(tx, idx, p); err != nil {
		return err
	}
	return tx.Commit()
}

// partitionSetTxn adds or replaces a partition in the transaction tx. It
// stores a copy, so the caller can change p after the call.
func partitionSetTxn(tx WriteTxn, idx uint64, p *structs.Partition) error {
	assert.That(p != nil, "a partition write has a definition")
	stored := p.Clone()
	stored.Normalize()
	if err := stored.Verify(); err != nil {
		return err
	}

	existing, err := tx.First(tablePartitions, indexID, stored.Name)
	if err != nil {
		return fmt.Errorf("failed partition lookup: %w", err)
	}
	stored.CreateIndex = idx
	if existing != nil {
		prev := asType[*structs.Partition](existing)
		if prev.IsDeleted() && !stored.IsDeleted() {
			return fmt.Errorf("%w: %q", acl.ErrPartitionBeingDeleted, stored.Name)
		}
		stored.CreateIndex = prev.CreateIndex
	}
	if stored.Name == acl.DefaultPartitionName {
		if stored.IsDeleted() {
			return fmt.Errorf("cannot delete the partition %q", acl.DefaultPartitionName)
		}
		if stored.DisableGossip {
			return fmt.Errorf("cannot disable the gossip pool of the partition %q", acl.DefaultPartitionName)
		}
	}
	stored.ModifyIndex = idx

	if err := tx.Insert(tablePartitions, stored); err != nil {
		return fmt.Errorf("failed inserting partition: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tablePartitions, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// PartitionDelete removes the row of a partition, and the row of its
// default namespace if there is one. It does not remove the other data of
// the partition: the delete routine does that first (ADR-0025 step 5). It
// refuses while the partition has a namespace other than default. A delete
// of a partition that is not there does nothing.
func (s *Store) PartitionDelete(idx uint64, name string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	name = acl.NormalizePartition(name)
	if name == "" {
		return fmt.Errorf("cannot delete the partition %q", acl.DefaultPartitionName)
	}
	existing, err := tx.First(tablePartitions, indexID, name)
	if err != nil {
		return fmt.Errorf("failed partition lookup: %w", err)
	}
	if existing == nil {
		return nil
	}
	if err := deletePartitionNamespacesTxn(tx, idx, name); err != nil {
		return err
	}
	if err := tx.Delete(tablePartitions, existing); err != nil {
		return fmt.Errorf("failed deleting partition: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tablePartitions, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return tx.Commit()
}

// deletePartitionNamespacesTxn removes the row of the default namespace of
// the partition. It gives an error when the partition has another
// namespace row.
func deletePartitionNamespacesTxn(tx WriteTxn, idx uint64, partition string) error {
	iter, err := tx.Get(tableNamespaces, indexID+"_prefix", namespaceQuery(partition, ""))
	if err != nil {
		return fmt.Errorf("failed namespace lookup: %w", err)
	}
	var defaultRow *structs.Namespace
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ns := asType[*structs.Namespace](raw)
		if acl.NormalizeNamespace(ns.Name) != "" {
			return fmt.Errorf("cannot delete the partition %q: it has the namespace %q", partition, ns.Name)
		}
		defaultRow = ns
	}
	if defaultRow == nil {
		return nil
	}
	if err := tx.Delete(tableNamespaces, defaultRow); err != nil {
		return fmt.Errorf("failed deleting namespace: %w", err)
	}
	return tx.Insert(tableIndex, &IndexEntry{tableNamespaces, idx})
}

// PartitionGet gives a partition. For the default partition without a row,
// it gives the built-in definition. For another partition that is not
// there, it gives nil.
func (s *Store) PartitionGet(ws memdb.WatchSet, name string) (uint64, *structs.Partition, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tablePartitions)
	p, err := partitionGetTxn(tx, ws, name)
	return idx, p, err
}

// partitionGetTxn gives a partition in the transaction tx. See PartitionGet.
func partitionGetTxn(tx ReadTxn, ws memdb.WatchSet, name string) (*structs.Partition, error) {
	lookup := acl.PartitionOrDefault(name)
	watchCh, raw, err := tx.FirstWatch(tablePartitions, indexID, lookup)
	if err != nil {
		return nil, fmt.Errorf("failed partition lookup: %w", err)
	}
	ws.Add(watchCh)
	if raw != nil {
		return asType[*structs.Partition](raw), nil
	}
	if lookup == acl.DefaultPartitionName {
		return structs.DefaultPartition(), nil
	}
	return nil, nil
}

// PartitionList gives all partitions in name order. The list always has the
// default partition.
func (s *Store) PartitionList(ws memdb.WatchSet) (uint64, []*structs.Partition, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tablePartitions)
	iter, err := tx.Get(tablePartitions, indexID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed partition lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result []*structs.Partition
	hasDefault := false
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		p := asType[*structs.Partition](raw)
		hasDefault = hasDefault || p.Name == acl.DefaultPartitionName
		result = append(result, p)
	}
	if !hasDefault {
		result = append(result, structs.DefaultPartition())
		slices.SortFunc(result, func(a, b *structs.Partition) int {
			return strings.Compare(a.Name, b.Name)
		})
	}
	return idx, result, nil
}

// partitionNamesTxn gives the normal names of all partitions: "" for the
// default partition, and the name of each row.
func partitionNamesTxn(tx ReadTxn, ws memdb.WatchSet) ([]string, error) {
	iter, err := tx.Get(tablePartitions, indexID)
	if err != nil {
		return nil, fmt.Errorf("failed partition lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	names := []string{""}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		if name := acl.NormalizePartition(asType[*structs.Partition](raw).Name); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// partitionWriteCheckTxn gives an error when a write cannot go into the
// partition: the partition is not there, or it has a delete request. The
// default partition always accepts writes. A write cannot use the wildcard.
func partitionWriteCheckTxn(tx ReadTxn, partition string) error {
	name := acl.NormalizePartition(partition)
	if name == "" {
		return nil
	}
	if name == acl.WildcardPartitionName {
		return fmt.Errorf("%w %q: a write cannot use the wildcard", acl.ErrInvalidPartitionName, name)
	}
	p, err := partitionGetTxn(tx, nil, name)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("%w: %q", acl.ErrPartitionNotFound, name)
	}
	if p.IsDeleted() {
		return fmt.Errorf("%w: %q", acl.ErrPartitionBeingDeleted, name)
	}
	return nil
}
