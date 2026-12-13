// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const tableSystemMetadata = "system-metadata"

// systemMetadataTableSchema gives the table schema of the system metadata.
func systemMetadataTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableSystemMetadata,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field:     "Key",
					Lowercase: true,
				},
			},
		},
	}
}

// SystemMetadataEntries gives the system metadata entries of the snapshot.
func (s *Snapshot) SystemMetadataEntries() ([]*structs.SystemMetadataEntry, error) {
	entries, err := s.tx.Get(tableSystemMetadata, "id")
	if err != nil {
		return nil, err
	}

	var ret []*structs.SystemMetadataEntry
	for wrapped := entries.Next(); wrapped != nil; wrapped = entries.Next() {
		ret = append(ret, asType[*structs.SystemMetadataEntry](wrapped))
	}

	return ret, nil
}

// SystemMetadataEntry adds a system metadata entry from a snapshot.
func (s *Restore) SystemMetadataEntry(entry *structs.SystemMetadataEntry) error {
	if err := s.tx.Insert(tableSystemMetadata, entry); err != nil {
		return fmt.Errorf("failed restoring system metadata object: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, entry.ModifyIndex, tableSystemMetadata); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// SystemMetadataSet adds or replaces a system metadata entry.
func (s *Store) SystemMetadataSet(idx uint64, entry *structs.SystemMetadataEntry) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := systemMetadataSetTxn(tx, idx, entry); err != nil {
		return err
	}

	return tx.Commit()
}

// systemMetadataSetTxn adds or replaces a system metadata entry in the
// transaction tx. The entry must have a key.
func systemMetadataSetTxn(tx WriteTxn, idx uint64, entry *structs.SystemMetadataEntry) error {
	if entry.Key == "" {
		return fmt.Errorf("missing key on system metadata")
	}

	currentRaw, err := tx.First(tableSystemMetadata, "id", entry.Key)
	if err != nil {
		return fmt.Errorf("failed system metadata lookup: %w", err)
	}

	entry.CreateIndex = idx
	if currentRaw != nil {
		entry.CreateIndex = asType[*structs.SystemMetadataEntry](currentRaw).CreateIndex
	}
	entry.ModifyIndex = idx

	if err := tx.Insert(tableSystemMetadata, entry); err != nil {
		return fmt.Errorf("failed inserting system metadata: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableSystemMetadata, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// SystemMetadataGet gives the system metadata entry of a key.
func (s *Store) SystemMetadataGet(ws memdb.WatchSet, key string) (uint64, *structs.SystemMetadataEntry, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()
	return systemMetadataGetTxn(tx, ws, key)
}

// systemMetadataGetTxn gives the system metadata entry of a key in the
// transaction tx.
func systemMetadataGetTxn(tx ReadTxn, ws memdb.WatchSet, key string) (uint64, *structs.SystemMetadataEntry, error) {
	idx := maxIndexTxn(tx, tableSystemMetadata)

	watchCh, current, err := tx.FirstWatch(tableSystemMetadata, "id", key)
	if err != nil {
		return 0, nil, fmt.Errorf("failed system metadata lookup: %w", err)
	}
	ws.Add(watchCh)

	if current == nil {
		return idx, nil, nil
	}

	entry, ok := current.(*structs.SystemMetadataEntry)
	if !ok {
		return 0, nil, fmt.Errorf("system metadata %q is an invalid type: %T", key, current)
	}

	return idx, entry, nil
}

// SystemMetadataList gives all the system metadata entries.
func (s *Store) SystemMetadataList(ws memdb.WatchSet) (uint64, []*structs.SystemMetadataEntry, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()
	return systemMetadataListTxn(tx, ws)
}

// systemMetadataListTxn gives all the system metadata entries in the
// transaction tx.
func systemMetadataListTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, []*structs.SystemMetadataEntry, error) {
	idx := maxIndexTxn(tx, tableSystemMetadata)

	iter, err := tx.Get(tableSystemMetadata, "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed system metadata lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var results []*structs.SystemMetadataEntry
	for v := iter.Next(); v != nil; v = iter.Next() {
		results = append(results, asType[*structs.SystemMetadataEntry](v))
	}
	return idx, results, nil
}

// SystemMetadataDelete deletes the system metadata entry with the key of
// entry.
func (s *Store) SystemMetadataDelete(idx uint64, entry *structs.SystemMetadataEntry) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := systemMetadataDeleteTxn(tx, idx, entry.Key); err != nil {
		return err
	}

	return tx.Commit()
}

// systemMetadataDeleteTxn deletes the system metadata entry of a key in the
// transaction tx. When the key does not exist, it does nothing.
func systemMetadataDeleteTxn(tx WriteTxn, idx uint64, key string) error {
	current, err := tx.First(tableSystemMetadata, "id", key)
	if err != nil {
		return fmt.Errorf("failed system metadata lookup: %w", err)
	}
	if current == nil {
		return nil
	}

	if err := tx.Delete(tableSystemMetadata, current); err != nil {
		return fmt.Errorf("failed removing system metadata: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableSystemMetadata, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}
