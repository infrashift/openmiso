// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableKVs        = "kvs"
	tableTombstones = "tombstones"

	indexSession = "session"
)

// kvsTableSchema gives the table schema of the KV entries (structs.DirEntry).
func kvsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableKVs,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer:      kvsIndexer(),
			},
			indexSession: {
				Name:         indexSession,
				AllowMissing: true,
				Unique:       false,
				Indexer: &memdb.UUIDFieldIndex{
					Field: "Session",
				},
			},
		},
	}
}

// indexFromIDValue gives the index key of a KV entry or a tombstone. The
// partition and the namespace come first, because most KV queries use a
// prefix of the key (ADR-0024, ADR-0025).
func indexFromIDValue(e singleValueID) ([]byte, error) {
	v := e.IDValue()
	if v == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(e.PartitionOrDefault()))
	b.String(strings.ToLower(e.NamespaceOrDefault()))
	b.String(v)
	return b.Bytes(), nil
}

// kvsPrefixKey gives the prefix key of a KV query as a string, for
// DeletePrefix. See prefixIndexForIDValue.
func kvsPrefixKey(prefix string, entMeta *acl.EnterpriseMeta) string {
	return strings.ToLower(entMeta.PartitionOrDefault()) + null + strings.ToLower(entMeta.NamespaceOrDefault()) + null + prefix
}

// kvsWriteCheckTxn gives an error when the namespace of the entry cannot
// accept a write. A release of a lock does not call it, so a session can
// end in a namespace with a delete request.
func kvsWriteCheckTxn(tx ReadTxn, entry *structs.DirEntry) error {
	return namespaceWriteCheckTxn(tx, &entry.EnterpriseMeta)
}

// tombstonesTableSchema gives the table schema of the tombstones. A KV
// delete writes a tombstone, so that the index of a key does not go back.
func tombstonesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableTombstones,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer:      kvsIndexer(),
			},
		},
	}
}

// KVs gives all the KV entries of the snapshot.
func (s *Snapshot) KVs() (memdb.ResultIterator, error) {
	return s.tx.Get(tableKVs, indexID+"_prefix")
}

// Tombstones gives all the tombstones of the graveyard.
func (s *Snapshot) Tombstones() (memdb.ResultIterator, error) {
	return s.store.kvsGraveyard.DumpTxn(s.tx)
}

// KVS adds a KV entry from a snapshot. For other inserts, use KVSSet.
func (s *Restore) KVS(entry *structs.DirEntry) error {
	if err := insertKVTxn(s.tx, entry, true, true); err != nil {
		return fmt.Errorf("failed inserting kvs entry: %w", err)
	}

	return nil
}

// Tombstone adds a tombstone from a snapshot. For other inserts, use
// Graveyard.InsertTxn.
func (s *Restore) Tombstone(stone *Tombstone) error {
	if err := s.store.kvsGraveyard.RestoreTxn(s.tx, stone); err != nil {
		return fmt.Errorf("failed restoring tombstone: %w", err)
	}
	return nil
}

// ReapTombstones deletes all the tombstones with an index of index or
// lower, so that the tombstones do not grow without a limit.
func (s *Store) ReapTombstones(idx, index uint64) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.kvsGraveyard.ReapTxn(tx, index); err != nil {
		return fmt.Errorf("failed to reap kvs tombstones: %w", err)
	}

	return tx.Commit()
}

// KVSSet writes a KV entry.
func (s *Store) KVSSet(idx uint64, entry *structs.DirEntry) error {
	entry.Normalize()
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := kvsWriteCheckTxn(tx, entry); err != nil {
		return err
	}
	if err := kvsSetTxn(tx, idx, entry, false); err != nil {
		return err
	}

	return tx.Commit()
}

// kvsSetTxn adds or updates a KV entry in the transaction tx. If
// updateSession is true, the entry sets its session, and the caller must
// examine the session first. If not, the entry keeps the current session.
func kvsSetTxn(tx WriteTxn, idx uint64, entry *structs.DirEntry, updateSession bool) error {
	raw, err := tx.First(tableKVs, indexID, entry)
	if err != nil {
		return fmt.Errorf("failed kvs lookup: %w", err)
	}
	var current *structs.DirEntry
	if raw != nil {
		current = asType[*structs.DirEntry](raw)
	}

	// The API gives null for a key with an empty value. The RPC codec gives
	// a zero-length value as an empty slice, so the store keeps nil.
	if len(entry.Value) == 0 {
		entry.Value = nil
	}

	entry.CreateIndex = idx
	if current != nil {
		entry.CreateIndex = current.CreateIndex
	}

	// Keep the current session, if the caller does not set it. A new entry
	// has no current session.
	if !updateSession {
		entry.Session = ""
		if current != nil {
			entry.Session = current.Session
		}
	}

	if current != nil && current.Equal(entry) {
		// The entry did not change, so do not write it. But set the
		// ModifyIndex of the input, because the TXN API gives a copy of it
		// in the response.
		entry.ModifyIndex = current.ModifyIndex
		return nil
	}
	entry.ModifyIndex = idx

	if err := insertKVTxn(tx, entry, false, false); err != nil {
		return fmt.Errorf("failed inserting kvs entry: %w", err)
	}

	return nil
}

// KVSGet gives the KV entry of the key, or nil.
func (s *Store) KVSGet(ws memdb.WatchSet, key string, entMeta *acl.EnterpriseMeta) (uint64, *structs.DirEntry, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	return kvsGetTxn(tx, ws, key, *entMeta)
}

// kvsGetTxn gives the KV entry of the key in the transaction tx, or nil.
func kvsGetTxn(tx ReadTxn, ws memdb.WatchSet, key string, entMeta acl.EnterpriseMeta) (uint64, *structs.DirEntry, error) {
	idx := kvsMaxIndex(tx, entMeta)

	watchCh, entry, err := tx.FirstWatch(tableKVs, indexID, Query{Value: key, EnterpriseMeta: entMeta})
	if err != nil {
		return 0, nil, fmt.Errorf("failed kvs lookup: %w", err)
	}
	ws.Add(watchCh)
	if entry != nil {
		return idx, asType[*structs.DirEntry](entry), nil
	}
	return idx, nil, nil
}

// KVSList gives all the KV entries with the prefix. An empty prefix gives
// all the entries. The index is the highest index of the entries and of
// their tombstones. For an empty prefix, it is the index of the tables.
func (s *Store) KVSList(ws memdb.WatchSet, prefix string, entMeta *acl.EnterpriseMeta) (uint64, structs.DirEntries, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	return s.kvsListTxn(tx, ws, prefix, *entMeta)
}

// kvsListTxn gives the KV entries with the prefix in the transaction tx.
func (s *Store) kvsListTxn(tx ReadTxn, ws memdb.WatchSet, prefix string, entMeta acl.EnterpriseMeta) (uint64, structs.DirEntries, error) {
	idx := kvsMaxIndex(tx, entMeta)

	lindex, entries, err := kvsListEntriesTxn(tx, ws, prefix, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed kvs lookup: %w", err)
	}

	// Use the highest index of the graveyard too. For an empty prefix the
	// list has all the entries, so use the index of the tables.
	if prefix != "" {
		var gindex uint64
		gindex, err = s.kvsGraveyard.GetMaxIndexTxn(tx, prefix, &entMeta)
		if err != nil {
			return 0, nil, fmt.Errorf("failed graveyard lookup: %w", err)
		}
		lindex = max(lindex, gindex)
	} else {
		lindex = idx
	}

	// Use the index of the entries when it is not zero. If not, use the
	// index of the tables.
	if lindex != 0 {
		idx = lindex
	}
	return idx, entries, nil
}

// KVSDelete deletes the entry of one key. It does not delete the keys
// below it.
func (s *Store) KVSDelete(idx uint64, key string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.kvsDeleteTxn(tx, idx, key, entMeta); err != nil {
		return err
	}

	return tx.Commit()
}

// kvsDeleteTxn deletes the KV entry of the key in the transaction tx, and
// writes a tombstone.
func (s *Store) kvsDeleteTxn(tx WriteTxn, idx uint64, key string, entMeta *acl.EnterpriseMeta) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	entry, err := tx.First(tableKVs, indexID, Query{Value: key, EnterpriseMeta: *entMeta})
	if err != nil {
		return fmt.Errorf("failed kvs lookup: %w", err)
	}
	if entry == nil {
		return nil
	}

	err = s.kvsGraveyard.InsertTxn(tx, key, idx, entMeta)
	if err != nil {
		return fmt.Errorf("failed adding to graveyard: %w", err)
	}

	return kvsDeleteWithEntry(tx, asType[*structs.DirEntry](entry), idx)
}

// KVSDeleteCAS deletes the KV entry of the key at the Raft index idx, if
// cidx is the ModifyIndex of the entry. If not, it does nothing.
func (s *Store) KVSDeleteCAS(idx, cidx uint64, key string, entMeta *acl.EnterpriseMeta) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	set, err := s.kvsDeleteCASTxn(tx, idx, cidx, key, entMeta)
	if !set || err != nil {
		return false, err
	}

	err = tx.Commit()
	return err == nil, err
}

// kvsDeleteCASTxn deletes the KV entry of the key in the transaction tx, if
// cidx is the ModifyIndex of the entry.
func (s *Store) kvsDeleteCASTxn(tx WriteTxn, idx, cidx uint64, key string, entMeta *acl.EnterpriseMeta) (bool, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	entry, err := tx.First(tableKVs, indexID, Query{Value: key, EnterpriseMeta: *entMeta})
	if err != nil {
		return false, fmt.Errorf("failed kvs lookup: %w", err)
	}

	// A different ModifyIndex changes nothing. A key without an entry
	// gives true, because the key is already deleted.
	e, ok := entry.(*structs.DirEntry)
	if !ok || e.ModifyIndex != cidx {
		return entry == nil, nil
	}

	if err := s.kvsDeleteTxn(tx, idx, key, entMeta); err != nil {
		return false, err
	}
	return true, nil
}

// KVSSetCAS writes the KV entry, if its ModifyIndex is the ModifyIndex of
// the current entry. The boolean result tells whether the write occurred.
func (s *Store) KVSSetCAS(idx uint64, entry *structs.DirEntry) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	set, err := kvsSetCASTxn(tx, idx, entry)
	if !set || err != nil {
		return false, err
	}

	err = tx.Commit()
	return err == nil, err
}

// kvsSetCASTxn writes the KV entry in the transaction tx, if its
// ModifyIndex is the ModifyIndex of the current entry. A ModifyIndex of 0
// writes the entry only if the key has no entry.
func kvsSetCASTxn(tx WriteTxn, idx uint64, entry *structs.DirEntry) (bool, error) {
	if err := kvsWriteCheckTxn(tx, entry); err != nil {
		return false, err
	}
	current, err := tx.First(tableKVs, indexID, entry)
	if err != nil {
		return false, fmt.Errorf("failed kvs lookup: %w", err)
	}

	if entry.ModifyIndex == 0 && current != nil {
		return false, nil
	}
	if entry.ModifyIndex != 0 && current == nil {
		return false, nil
	}
	e, ok := current.(*structs.DirEntry)
	if ok && entry.ModifyIndex != 0 && entry.ModifyIndex != e.ModifyIndex {
		return false, nil
	}

	if err := kvsSetTxn(tx, idx, entry, false); err != nil {
		return false, err
	}
	return true, nil
}

// KVSDeleteTree deletes all the KV entries with the prefix. If it deletes
// an entry, it sets the index. If not, it does nothing.
func (s *Store) KVSDeleteTree(idx uint64, prefix string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.kvsDeleteTreeTxn(tx, idx, prefix, entMeta); err != nil {
		return err
	}

	return tx.Commit()
}

// KVSLockDelay gives the expiration time of the lock delay of the key.
func (s *Store) KVSLockDelay(key string, entMeta *acl.EnterpriseMeta) time.Time {
	return s.lockDelay.GetExpiration(key, entMeta)
}

// KVSLock writes the KV entry, as KVSSet does, but only if the session of
// the entry gets the lock.
func (s *Store) KVSLock(idx uint64, entry *structs.DirEntry) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	locked, err := kvsLockTxn(tx, idx, entry)
	if !locked || err != nil {
		return false, err
	}

	err = tx.Commit()
	return err == nil, err
}

// kvsLockTxn writes the KV entry in the transaction tx, if the session of
// the entry gets the lock.
func kvsLockTxn(tx WriteTxn, idx uint64, entry *structs.DirEntry) (bool, error) {
	if entry.Session == "" {
		return false, fmt.Errorf("missing session")
	}
	if err := kvsWriteCheckTxn(tx, entry); err != nil {
		return false, err
	}

	sess, err := tx.First(tableSessions, indexID, Query{Value: entry.Session, EnterpriseMeta: entry.EnterpriseMeta})
	if err != nil {
		return false, fmt.Errorf("failed session lookup: %w", err)
	}
	if sess == nil {
		return false, fmt.Errorf("invalid session %#v", entry.Session)
	}

	raw, err := tx.First(tableKVs, indexID, entry)
	if err != nil {
		return false, fmt.Errorf("failed kvs lookup: %w", err)
	}

	entry.CreateIndex = idx
	entry.LockIndex = 1
	if raw != nil {
		current := asType[*structs.DirEntry](raw)
		switch current.Session {
		case entry.Session:
			// The session holds the lock already.
			entry.CreateIndex = current.CreateIndex
			entry.LockIndex = current.LockIndex
		case "":
			// The session gets a new lock.
			entry.CreateIndex = current.CreateIndex
			entry.LockIndex = current.LockIndex + 1
		default:
			// A different session holds the lock.
			return false, nil
		}
	}
	entry.ModifyIndex = idx

	err = kvsSetTxn(tx, idx, entry, true)
	if err != nil {
		return false, err
	}
	return true, nil
}

// KVSUnlock writes the KV entry, as KVSSet does, but only if the session
// of the entry holds the lock. The key must exist and have a lock.
func (s *Store) KVSUnlock(idx uint64, entry *structs.DirEntry) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	unlocked, err := kvsUnlockTxn(tx, idx, entry)
	if !unlocked || err != nil {
		return false, err
	}

	err = tx.Commit()
	return err == nil, err
}

// kvsUnlockTxn writes the KV entry without a session in the transaction
// tx, if the session of the entry holds the lock.
func kvsUnlockTxn(tx WriteTxn, idx uint64, entry *structs.DirEntry) (bool, error) {
	if entry.Session == "" {
		return false, fmt.Errorf("missing session")
	}

	raw, err := tx.First(tableKVs, indexID, entry)
	if err != nil {
		return false, fmt.Errorf("failed kvs lookup: %w", err)
	}
	if raw == nil {
		return false, nil
	}

	current := asType[*structs.DirEntry](raw)
	if current.Session != entry.Session {
		return false, nil
	}

	entry.Session = ""
	entry.LockIndex = current.LockIndex
	entry.CreateIndex = current.CreateIndex
	entry.ModifyIndex = idx

	err = kvsSetTxn(tx, idx, entry, true)
	if err != nil {
		return false, err
	}
	return true, nil
}

// kvsCheckSessionTxn gives the KV entry of the key, if session is the
// session of the entry. If not, it gives an error.
func kvsCheckSessionTxn(tx WriteTxn, key, session string, entMeta *acl.EnterpriseMeta) (*structs.DirEntry, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	entry, err := tx.First(tableKVs, indexID, Query{Value: key, EnterpriseMeta: *entMeta})
	if err != nil {
		return nil, fmt.Errorf("failed kvs lookup: %w", err)
	}
	if entry == nil {
		return nil, fmt.Errorf("failed to check session, key %q doesn't exist", key)
	}

	e := asType[*structs.DirEntry](entry)
	if e.Session != session {
		return nil, fmt.Errorf("failed session check for key %q, current session %q != %q", key, e.Session, session)
	}

	return e, nil
}

// kvsCheckIndexTxn gives the KV entry of the key, if cidx is the
// ModifyIndex of the entry. If not, it gives an error.
func kvsCheckIndexTxn(tx WriteTxn, key string, cidx uint64, entMeta acl.EnterpriseMeta) (*structs.DirEntry, error) {
	entry, err := tx.First(tableKVs, indexID, Query{Value: key, EnterpriseMeta: entMeta})
	if err != nil {
		return nil, fmt.Errorf("failed kvs lookup: %w", err)
	}
	if entry == nil {
		return nil, fmt.Errorf("failed to check index, key %q doesn't exist", key)
	}

	e := asType[*structs.DirEntry](entry)
	if e.ModifyIndex != cidx {
		return nil, fmt.Errorf("failed index check for key %q, current modify index %d != %d", key, e.ModifyIndex, cidx)
	}

	return e, nil
}
