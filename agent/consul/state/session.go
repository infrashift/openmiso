// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableSessions      = "sessions"
	tableSessionChecks = "session_checks"

	indexNodeCheck = "node_check"
)

// indexFromSession gives the index key of the lowercase ID of a session.
func indexFromSession(e *structs.Session) ([]byte, error) {
	v := strings.ToLower(e.ID)
	if v == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(v)
	return b.Bytes(), nil
}

// sessionsTableSchema gives the table schema of the sessions.
func sessionsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableSessions,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer:      sessionIndexer(),
			},
			indexNode: {
				Name:         indexNode,
				AllowMissing: false,
				Unique:       false,
				Indexer:      nodeSessionsIndexer(),
			},
		},
	}
}

// sessionChecksTableSchema gives the table schema of the session checks.
func sessionChecksTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableSessionChecks,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer:      idCheckIndexer(),
			},
			indexNodeCheck: {
				Name:         indexNodeCheck,
				AllowMissing: false,
				Unique:       false,
				Indexer:      nodeChecksIndexer(),
			},
			indexSession: {
				Name:         indexSession,
				AllowMissing: false,
				Unique:       false,
				Indexer:      sessionCheckIndexer(),
			},
		},
	}
}

// indexNodeFromSession gives the index key of the node of a session.
func indexNodeFromSession(e *structs.Session) ([]byte, error) {
	v := strings.ToLower(e.Node)
	if v == "" {
		return nil, errMissingValueForIndex
	}
	var b indexBuilder

	b.String(v)
	return b.Bytes(), nil
}

// indexFromNodeCheckIDSession gives the index key of the node, the check
// and the session of a sessionCheck.
func indexFromNodeCheckIDSession(e *sessionCheck) ([]byte, error) {
	var b indexBuilder
	v := strings.ToLower(e.Node)
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)

	v = strings.ToLower(string(e.CheckID.ID))
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)
	addTenancy(&b, e.CheckID.PartitionOrDefault(), e.CheckID.NamespaceOrDefault())

	v = strings.ToLower(e.Session)
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)

	return b.Bytes(), nil
}

// indexSessionCheckFromSession gives the index key of the session of a
// sessionCheck.
func indexSessionCheckFromSession(e *sessionCheck) ([]byte, error) {
	var b indexBuilder
	v := strings.ToLower(e.Session)
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)

	return b.Bytes(), nil
}

// CheckIDIndex is the index of the CheckID field of an object.
type CheckIDIndex struct{}

// FromObject gives the lowercase key of the CheckID field of obj.
func (index *CheckIDIndex) FromObject(obj interface{}) (ok bool, key []byte, err error) {
	v := reflect.ValueOf(obj)
	v = reflect.Indirect(v) // Follow the pointer, if obj is a pointer.

	fv := v.FieldByName("CheckID")
	isPtr := fv.Kind() == reflect.Pointer
	fv = reflect.Indirect(fv)
	if !isPtr && !fv.IsValid() || !fv.CanInterface() {
		return false, nil,
			fmt.Errorf("field 'CheckID' for %#v is invalid %v ", obj, isPtr)
	}

	checkID, ok := fv.Interface().(structs.CheckID)
	if !ok {
		return false, nil, fmt.Errorf("field 'CheckID' is not of type structs.CheckID")
	}

	// Use the lowercase ID and a null terminator.
	id := strings.ToLower(string(checkID.ID)) + "\x00"

	return true, []byte(id), nil
}

// FromArgs gives the lowercase key of one string argument.
func (index *CheckIDIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	arg, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("argument must be a string: %#v", args[0])
	}

	arg = strings.ToLower(arg)

	// Add a null terminator.
	arg += "\x00"
	return []byte(arg), nil
}

// PrefixFromArgs gives the key of FromArgs without the null terminator.
func (index *CheckIDIndex) PrefixFromArgs(args ...interface{}) ([]byte, error) {
	val, err := index.FromArgs(args...)
	if err != nil {
		return nil, err
	}

	// Remove the null terminator. The rest is the prefix.
	n := len(val)
	if n > 0 {
		return val[:n-1], nil
	}
	return val, nil
}

// Sessions gives all the sessions of the snapshot.
func (s *Snapshot) Sessions() (memdb.ResultIterator, error) {
	iter, err := s.tx.Get(tableSessions, indexID)
	if err != nil {
		return nil, err
	}
	return iter, nil
}

// Session adds a session from a snapshot. For other inserts, use
// SessionCreate.
func (s *Restore) Session(sess *structs.Session) error {
	if err := insertSessionTxn(s.tx, sess, sess.ModifyIndex, true, true); err != nil {
		return fmt.Errorf("failed inserting session: %w", err)
	}

	return nil
}

// SessionCreate registers a new session in the store.
func (s *Store) SessionCreate(idx uint64, sess *structs.Session) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	// This code can replace a session with the same ID, which is not
	// correct. The endpoint gives each new session a unique ID, so this
	// does not occur. Do not call it with the ID of a current session.
	if err := sessionCreateTxn(tx, idx, sess); err != nil {
		return err
	}

	return tx.Commit()
}

// sessionCreateTxn adds a session in the transaction tx. The node and each
// health check of the session must exist, and no check can be critical.
func sessionCreateTxn(tx WriteTxn, idx uint64, sess *structs.Session) error {
	if sess.ID == "" {
		return ErrMissingSessionID
	}

	switch sess.Behavior {
	case "":
		// The default behavior is release.
		sess.Behavior = structs.SessionKeysRelease
	case structs.SessionKeysRelease, structs.SessionKeysDelete:
	default:
		return fmt.Errorf("invalid session behavior: %s", sess.Behavior)
	}

	// The store does not use ModifyIndex of a session, but set it for
	// a consistent value.
	sess.CreateIndex = idx
	sess.ModifyIndex = idx

	node, err := tx.First(tableNodes, indexID, Query{Value: sess.Node, EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(sess.PartitionOrDefault())})
	if err != nil {
		return fmt.Errorf("failed node lookup: %w", err)
	}
	if node == nil {
		return ErrMissingNode
	}

	if err := namespaceWriteCheckTxn(tx, &sess.EnterpriseMeta); err != nil {
		return err
	}
	if err := validateSessionChecksTxn(tx, sess); err != nil {
		return err
	}

	if err := insertSessionTxn(tx, sess, idx, false, false); err != nil {
		return fmt.Errorf("failed inserting session: %w", err)
	}

	return nil
}

// SessionGet gives an active session.
func (s *Store) SessionGet(ws memdb.WatchSet, sessionID string, entMeta *acl.EnterpriseMeta) (uint64, *structs.Session, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxnSessions(tx, entMeta)

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	watchCh, raw, err := tx.FirstWatch(tableSessions, indexID, Query{Value: sessionID, EnterpriseMeta: *entMeta})
	if err != nil {
		return 0, nil, fmt.Errorf("failed session lookup: %w", err)
	}
	ws.Add(watchCh)

	if session := sessionInNamespace(raw, entMeta); session != nil {
		return idx, session, nil
	}
	return idx, nil, nil
}

// sessionInNamespace gives the session of raw when it is in the namespace
// of entMeta, or nil. The session ID is unique in all namespaces, so the ID
// index has no namespace part (ADR-0024).
func sessionInNamespace(raw interface{}, entMeta *acl.EnterpriseMeta) *structs.Session {
	if raw == nil {
		return nil
	}
	session := asType[*structs.Session](raw)
	ns := strings.ToLower(entMeta.NamespaceOrDefault())
	if ns != acl.WildcardName && ns != strings.ToLower(session.NamespaceOrDefault()) {
		return nil
	}
	return session
}

// NodeSessions gives the active sessions of a node and the index of the
// sessions table.
func (s *Store) NodeSessions(ws memdb.WatchSet, nodeID string, entMeta *acl.EnterpriseMeta) (uint64, structs.Sessions, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxnSessions(tx, entMeta)

	result, err := nodeSessionsTxn(tx, ws, nodeID, entMeta)
	if err != nil {
		return 0, nil, err
	}
	return idx, result, nil
}

// SessionDestroy deletes an active session. It also runs the destroy
// behavior of the session on its KV entries.
func (s *Store) SessionDestroy(idx uint64, sessionID string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.deleteSessionTxn(tx, idx, sessionID, entMeta); err != nil {
		return err
	}

	return tx.Commit()
}

// deleteSessionTxn deletes a session in the transaction tx. It releases or
// deletes the KV entries that the session holds, and deletes its check
// mappings and its prepared queries.
func (s *Store) deleteSessionTxn(tx WriteTxn, idx uint64, sessionID string, entMeta *acl.EnterpriseMeta) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	raw, err := tx.First(tableSessions, indexID, Query{Value: sessionID, EnterpriseMeta: *entMeta})
	if err != nil {
		return fmt.Errorf("failed session lookup: %w", err)
	}
	session := sessionInNamespace(raw, entMeta)
	if session == nil {
		return nil
	}

	// Delete the session and write the new index.
	if err := sessionDeleteWithSession(tx, session, idx); err != nil {
		return fmt.Errorf("failed deleting session: %w", err)
	}
	if err := s.invalidateSessionKeysTxn(tx, idx, session); err != nil {
		return err
	}
	if err := deleteSessionChecksTxn(tx, sessionID, entMeta); err != nil {
		return err
	}
	return deleteSessionQueriesTxn(tx, idx, sessionID)
}

// invalidateSessionKeysTxn releases or deletes each KV entry that the
// session holds, as the behavior of the session tells. Each key gets the
// lock delay of the session.
func (s *Store) invalidateSessionKeysTxn(tx WriteTxn, idx uint64, session *structs.Session) error {
	// A session without keys still needs a known behavior.
	if session.Behavior != structs.SessionKeysRelease && session.Behavior != structs.SessionKeysDelete {
		return fmt.Errorf("unknown session behavior %#v", session.Behavior)
	}
	delay := min(session.LockDelay, structs.MaxLockDelay)

	// Use one time for all the delays.
	now := time.Now()

	entries, err := tx.Get(tableKVs, indexSession, session.ID)
	if err != nil {
		return fmt.Errorf("failed kvs lookup: %w", err)
	}
	var kvs []*structs.DirEntry
	for raw := entries.Next(); raw != nil; raw = entries.Next() {
		kvs = append(kvs, asType[*structs.DirEntry](raw))
	}

	// Each key uses its own namespace. A session can hold keys of another
	// namespace.
	for _, entry := range kvs {
		if err := s.invalidateSessionKeyTxn(tx, idx, session.Behavior, entry, &entry.EnterpriseMeta); err != nil {
			return err
		}
		if delay > 0 {
			s.lockDelay.SetExpiration(entry.Key, now, delay, &entry.EnterpriseMeta)
		}
	}
	return nil
}

// invalidateSessionKeyTxn releases or deletes one KV entry of a session.
func (s *Store) invalidateSessionKeyTxn(
	tx WriteTxn, idx uint64, behavior structs.SessionBehavior, entry *structs.DirEntry, entMeta *acl.EnterpriseMeta,
) error {
	switch behavior {
	case structs.SessionKeysRelease:
		// Change a clone, so that the set obeys the transaction.
		e := entry.Clone()
		e.Session = ""
		if err := kvsSetTxn(tx, idx, e, true); err != nil {
			return fmt.Errorf("failed kvs update: %w", err)
		}
	case structs.SessionKeysDelete:
		if err := s.kvsDeleteTxn(tx, idx, entry.Key, entMeta); err != nil {
			return fmt.Errorf("failed kvs delete: %w", err)
		}
	default:
		return fmt.Errorf("unknown session behavior %#v", behavior)
	}
	return nil
}

// deleteSessionChecksTxn deletes the check mappings of a session.
func deleteSessionChecksTxn(tx WriteTxn, sessionID string, entMeta *acl.EnterpriseMeta) error {
	mappings, err := tx.Get(tableSessionChecks, indexSession, Query{Value: sessionID, EnterpriseMeta: *entMeta})
	if err != nil {
		return fmt.Errorf("failed session checks lookup: %w", err)
	}
	var objs []interface{}
	for mapping := mappings.Next(); mapping != nil; mapping = mappings.Next() {
		objs = append(objs, mapping)
	}

	// Delete in a second loop. A delete in the first loop changes the
	// iterator.
	for _, obj := range objs {
		if err := tx.Delete(tableSessionChecks, obj); err != nil {
			return fmt.Errorf("failed deleting session check: %w", err)
		}
	}
	return nil
}

// deleteSessionQueriesTxn deletes the prepared queries of a session.
func deleteSessionQueriesTxn(tx WriteTxn, idx uint64, sessionID string) error {
	queries, err := tx.Get("prepared-queries", "session", sessionID)
	if err != nil {
		return fmt.Errorf("failed prepared query lookup: %w", err)
	}
	var ids []string
	for wrapped := queries.Next(); wrapped != nil; wrapped = queries.Next() {
		ids = append(ids, toPreparedQuery(wrapped).ID)
	}

	// Delete in a second loop. A delete in the first loop changes the
	// iterator.
	for _, id := range ids {
		if err := preparedQueryDeleteTxn(tx, idx, id); err != nil {
			return fmt.Errorf("failed prepared query delete: %w", err)
		}
	}
	return nil
}
