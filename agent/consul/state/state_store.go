// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// The sentinel errors of the state store.
var (
	// ErrMissingNode tells that an operation needs a node registration
	// that does not exist.
	ErrMissingNode = errors.New("missing node registration") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingService tells that an operation needs a service
	// registration that does not exist.
	ErrMissingService = errors.New("missing service registration") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingSessionID tells that a session registration has no ID.
	ErrMissingSessionID = errors.New("missing session ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLTokenSecret tells that a token set has a token without
	// a SecretID.
	ErrMissingACLTokenSecret = errors.New("missing ACL Token SecretID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLTokenAccessor tells that a token set has a token
	// without an AccessorID.
	ErrMissingACLTokenAccessor = errors.New("missing ACL Token AccessorID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrTokenHasNoPrivileges tells that a token set has a token without
	// policies, roles or service identities, and the caller needs at
	// least one.
	ErrTokenHasNoPrivileges = errors.New("token has no privileges") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLPolicyID tells that a policy set has a policy without
	// an ID.
	ErrMissingACLPolicyID = errors.New("missing ACL Policy ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLPolicyName tells that a policy set has a policy without
	// a name.
	ErrMissingACLPolicyName = errors.New("missing ACL Policy Name") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLRoleID tells that a role set has a role without an ID.
	ErrMissingACLRoleID = errors.New("missing ACL Role ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLRoleName tells that a role set has a role without a
	// name.
	ErrMissingACLRoleName = errors.New("missing ACL Role Name") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLBindingRuleID tells that a binding rule set has a rule
	// without an ID.
	ErrMissingACLBindingRuleID = errors.New("missing ACL Binding Rule ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLBindingRuleAuthMethod tells that a binding rule set has
	// a rule without an auth method.
	ErrMissingACLBindingRuleAuthMethod = errors.New("missing ACL Binding Rule Auth Method") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLAuthMethodName tells that an auth method set has a
	// method without a name.
	ErrMissingACLAuthMethodName = errors.New("missing ACL Auth Method Name") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingACLAuthMethodType tells that an auth method set has a
	// method without a type.
	ErrMissingACLAuthMethodType = errors.New("missing ACL Auth Method Type") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingQueryID tells that a query set has a query without an ID.
	ErrMissingQueryID = errors.New("missing Query ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingCARootID tells that a CA root set has a root without an ID.
	ErrMissingCARootID = errors.New("missing CA Root ID") // semscope: allow(NASA-P10-06) a sentinel error

	// ErrMissingIntentionID tells that an intention set has an intention
	// without an ID.
	ErrMissingIntentionID = errors.New("missing Intention ID") // semscope: allow(NASA-P10-06) a sentinel error
)

// watchLimit is the soft limit of the watches of one query that waits for
// a change. A query with more watches watches the full table. No value is correct for
// all clusters. Operators with many servers gave this value (upstream pull
// request 7200).
const watchLimit = 8192

// Store holds all the state of the cluster: the node, service and check
// registrations, the KV entries and more. The database is in memory, and
// the FSM makes it from the Raft log.
type Store struct {
	schema *memdb.DBSchema
	db     *changeTrackerDB

	// abandonCh tells the watchers that the server abandoned the store,
	// usually because of a restore. The store only closes it.
	abandonCh chan struct{}

	// kvsGraveyard holds the tombstones of the KV store.
	kvsGraveyard *Graveyard

	// lockDelay holds the expiration times of the key locks.
	lockDelay *Delay
}

// Snapshot is a point-in-time view of the store. It is a read transaction
// on the full store.
type Snapshot struct {
	store     *Store
	tx        AbortTxn
	lastIndex uint64
}

// Restore writes a large quantity of data into the store.
type Restore struct {
	store *Store
	tx    *txn
}

// sessionCheck is a row of the many-to-one table that links each check of
// a session to the session. Only the store uses it.
type sessionCheck struct {
	Node    string
	Session string

	CheckID structs.CheckID
	acl.EnterpriseMeta
}

// NewStateStore makes a new in-memory state store.
func NewStateStore(gc *TombstoneGC) *Store {
	schema := newDBSchema()
	db, err := memdb.NewMemDB(schema)
	// NewMemDB fails only for a schema that is not valid. The schema is
	// static and the tests examine it, so an error is a fault of the
	// program.
	assert.That(err == nil, "the state store schema is not valid")
	s := &Store{
		schema:       schema,
		abandonCh:    make(chan struct{}),
		kvsGraveyard: NewGraveyard(gc),
		lockDelay:    NewDelay(),
		db: &changeTrackerDB{
			db:             db,
			publisher:      stream.NoOpEventPublisher{},
			processChanges: processDBChanges,
		},
	}
	return s
}

// NewStateStoreWithEventPublisher makes a new state store that publishes
// its change events with publisher.
func NewStateStoreWithEventPublisher(gc *TombstoneGC, publisher EventPublisher) *Store {
	store := NewStateStore(gc)
	store.db.publisher = publisher

	return store
}

// Snapshot makes a point-in-time snapshot of the full database.
func (s *Store) Snapshot() *Snapshot {
	tx := s.db.Txn(false)

	tables := make([]string, 0, len(s.schema.Tables))
	for table := range s.schema.Tables {
		tables = append(tables, table)
	}
	idx := maxIndexTxn(tx, tables...)

	return &Snapshot{s, tx, idx}
}

// WalkAllTables calls fn for each item of each table. Only tests use it. Do
// not use it in product code.
func (s *Store) WalkAllTables(fn func(table string, item interface{}) bool) error { // semscope: allow(NASA-P10-09) the test gives the visit function.
	snap := s.Snapshot()
	defer snap.Close()

	for name := range s.schema.Tables {
		iter, err := snap.tx.Get(name, indexID)
		if err != nil {
			return fmt.Errorf("error walking table %q: %w", name, err)
		}
		for item := iter.Next(); item != nil; item = iter.Next() {
			if keepGoing := fn(name, item); !keepGoing {
				break
			}
		}
	}

	return nil
}

// LastIndex gives the last index that changed the data of the snapshot.
func (s *Snapshot) LastIndex() uint64 {
	return s.lastIndex
}

// Indexes gives the table indexes of the snapshot.
func (s *Snapshot) Indexes() (memdb.ResultIterator, error) {
	return s.tx.Get(tableIndex, indexID)
}

// IndexRestore adds a table index from a snapshot.
func (s *Restore) IndexRestore(idx *IndexEntry) error {
	if err := s.tx.Insert(tableIndex, idx); err != nil {
		return fmt.Errorf("index insert failed: %w", err)
	}
	return nil
}

// Close ends the read transaction of the snapshot.
func (s *Snapshot) Close() {
	s.tx.Abort()
}

// Restore gives a Restore that writes a large quantity of data into the
// store in one transaction.
func (s *Store) Restore() *Restore {
	tx := s.db.WriteTxnRestore()
	return &Restore{s, tx}
}

// Abort discards the changes of a restore. Call Abort or Commit for each
// restore.
func (s *Restore) Abort() {
	s.tx.Abort()
}

// Commit commits the changes of a restore. Call Abort or Commit for each
// restore.
func (s *Restore) Commit() error {
	return s.tx.Commit()
}

// AbandonCh gives a channel that closes when the server abandons the store.
func (s *Store) AbandonCh() <-chan struct{} {
	return s.abandonCh
}

// Abandon tells the watchers that the server abandoned the store. Call it one time
// only: a second call closes a closed channel and stops the program.
func (s *Store) Abandon() {
	close(s.abandonCh)
}

// maxIndex gives the highest index of the index keys (for example, table
// names).
func (s *Store) maxIndex(keys ...string) uint64 {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return maxIndexTxn(tx, keys...)
}

// maxIndexTxn gives the highest index of the index keys (for example,
// table names) in the transaction tx.
func maxIndexTxn(tx ReadTxn, keys ...string) uint64 {
	return maxIndexWatchTxn(tx, nil, keys...)
}

// maxIndexWatchTxn gives the highest index of the index keys, and adds a
// watch for each key to ws.
func maxIndexWatchTxn(tx ReadTxn, ws memdb.WatchSet, keys ...string) uint64 {
	var lindex uint64
	for _, key := range keys {
		ch, ti, err := tx.FirstWatch(tableIndex, "id", key)
		// The index table and its id index are static, so a lookup error
		// is a fault of the program.
		assert.That(err == nil, "the lookup in the index table failed")
		if idx, ok := ti.(*IndexEntry); ok && idx.Value > lindex {
			lindex = idx.Value
		}
		ws.Add(ch)
	}
	return lindex
}

// indexUpdateMaxTxn sets the index of a table to idx, if idx is higher
// than the current index.
func indexUpdateMaxTxn(tx WriteTxn, idx uint64, key string) error {
	ti, err := tx.First(tableIndex, indexID, key)
	if err != nil {
		return fmt.Errorf("failed to retrieve existing index: %w", err)
	}

	// For an update, compare idx with the current index.
	if ti != nil {
		cur, ok := ti.(*IndexEntry)
		if !ok {
			return fmt.Errorf("failed updating index %T need to be `*IndexEntry`", ti)
		}
		// The current index is newer. Do not change it.
		if idx <= cur.Value {
			return nil
		}
	}

	if err := tx.Insert(tableIndex, &IndexEntry{key, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}
