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
// The table has no row for the default namespace until a write changes it.
// A read gives the built-in definition when the row is not there.
func namespacesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableNamespaces,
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

	existing, err := tx.First(tableNamespaces, indexID, stored.Name)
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

// NamespaceDelete removes the row of a namespace. It does not remove the
// data of the namespace: the delete routine does that first (ADR-0024 step
// 5). A delete of a namespace that is not there does nothing.
func (s *Store) NamespaceDelete(idx uint64, name string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	name = acl.NormalizeNamespace(name)
	if name == "" {
		return fmt.Errorf("cannot delete the namespace %q", acl.DefaultNamespaceName)
	}
	existing, err := tx.First(tableNamespaces, indexID, name)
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

// NamespaceGet gives a namespace. For the default namespace without a row,
// it gives the built-in definition. For another namespace that is not
// there, it gives nil.
func (s *Store) NamespaceGet(ws memdb.WatchSet, name string) (uint64, *structs.Namespace, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tableNamespaces)
	ns, err := namespaceGetTxn(tx, ws, name)
	return idx, ns, err
}

// namespaceGetTxn gives a namespace in the transaction tx. See NamespaceGet.
func namespaceGetTxn(tx ReadTxn, ws memdb.WatchSet, name string) (*structs.Namespace, error) {
	lookup := acl.NamespaceOrDefault(acl.NormalizeNamespace(name))
	watchCh, raw, err := tx.FirstWatch(tableNamespaces, indexID, lookup)
	if err != nil {
		return nil, fmt.Errorf("failed namespace lookup: %w", err)
	}
	ws.Add(watchCh)
	if raw != nil {
		return asType[*structs.Namespace](raw), nil
	}
	if lookup == acl.DefaultNamespaceName {
		return structs.DefaultNamespace(), nil
	}
	return nil, nil
}

// NamespaceList gives all namespaces in name order. The list always has the
// default namespace.
func (s *Store) NamespaceList(ws memdb.WatchSet) (uint64, []*structs.Namespace, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexTxn(tx, tableNamespaces)
	iter, err := tx.Get(tableNamespaces, indexID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed namespace lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result []*structs.Namespace
	hasDefault := false
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ns := asType[*structs.Namespace](raw)
		hasDefault = hasDefault || ns.Name == acl.DefaultNamespaceName
		result = append(result, ns)
	}
	if !hasDefault {
		result = append(result, structs.DefaultNamespace())
		slices.SortFunc(result, func(a, b *structs.Namespace) int {
			return strings.Compare(a.Name, b.Name)
		})
	}
	return idx, result, nil
}

// namespaceWriteCheckTxn gives an error when a write cannot go into the
// namespace: the namespace is not there, or it has a delete request. The
// default namespace always accepts writes. Until step 4 of ADR-0025, a write
// must be in the default partition.
func namespaceWriteCheckTxn(tx ReadTxn, entMeta *acl.EnterpriseMeta) error {
	if err := entMeta.RequireDefaultPartition(); err != nil {
		return err
	}
	name := acl.NormalizeNamespace(entMeta.NamespaceOrEmpty())
	if name == "" {
		return nil
	}
	if name == acl.WildcardName {
		return fmt.Errorf("%w %q: a write cannot use the wildcard", acl.ErrInvalidNamespaceName, name)
	}
	ns, err := namespaceGetTxn(tx, nil, name)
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
