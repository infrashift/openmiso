// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"sync"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbsubscribe"
)

// asType gives a value that memdb returns as the type of its table. Each
// table holds values of one type only, so a different type is a fault of
// the program.
func asType[T any](raw interface{}) T {
	v, ok := raw.(T)
	assert.That(ok, "a memdb table holds a value of a different type")
	return v
}

// ReadTxn is the read part of a memdb.Txn.
type ReadTxn interface {
	Get(table, index string, args ...interface{}) (memdb.ResultIterator, error)
	First(table, index string, args ...interface{}) (interface{}, error)
	FirstWatch(table, index string, args ...interface{}) (<-chan struct{}, interface{}, error)
}

// AbortTxn is a ReadTxn with an Abort method that ends the transaction.
type AbortTxn interface {
	ReadTxn
	Abort()
}

// ReadDB is a DB that gives read-only transactions.
type ReadDB interface {
	ReadTxn() AbortTxn
}

// WriteTxn is the write part of a memdb.Txn.
type WriteTxn interface {
	ReadTxn
	Defer(func()) // semscope: allow(NASA-P10-09) memdb.Txn has this method.
	Delete(table string, obj interface{}) error
	DeleteAll(table, index string, args ...interface{}) (int, error)
	DeletePrefix(table string, index string, prefix string) (bool, error)
	Insert(table string, obj interface{}) error
}

// Changes is a memdb.Changes with the Raft index of the changes.
type Changes struct {
	// Index is the latest index when the transaction committed the changes.
	Index   uint64
	Changes memdb.Changes
}

// changeTrackerDB is a memdb.MemDB that sets TrackChanges on each write
// transaction. When the transaction commits, the store:
//  1. Updates the usage data with the changes.
//  2. Sends the changes to the event publisher, which makes the change events.
type changeTrackerDB struct {
	db             *memdb.MemDB
	publisher      EventPublisher
	processChanges prePublishFuncType
}

// EventPublisher publishes the change events of the store to subscribers.
type EventPublisher interface {
	Publish([]stream.Event)
	RegisterHandler(stream.Topic, stream.SnapshotFunc, bool) error
	Subscribe(*stream.SubscribeRequest) (*stream.Subscription, error)
}

// Txn gives a read-only transaction, as memdb.DB.Txn does. A write
// transaction is not permitted here: use WriteTxn.
//
// Deprecated: use ReadTxn or WriteTxn.
func (c *changeTrackerDB) Txn(write bool) *memdb.Txn {
	assert.That(!write, "use db.WriteTxn(idx) for a write transaction, not db.Txn(true)")
	return c.ReadTxn()
}

// ReadTxn gives a read-only transaction.
func (c *changeTrackerDB) ReadTxn() *memdb.Txn {
	return c.db.Txn(false)
}

// WriteTxn gives a write transaction of the state store. The transaction
// records its changes, and Commit publishes the events of the changes.
//
// idx must be the index of the current Raft operation. Almost all changes
// to the state occur when Raft applies a log entry, so the caller has that
// index. A restore into an empty memdb.DB, and a test that writes data
// directly, can use WriteTxnRestore.
func (c *changeTrackerDB) WriteTxn(idx uint64) *txn {
	t := &txn{
		Txn:        c.db.Txn(true),
		Index:      idx,
		publish:    c.publisher.Publish,
		prePublish: c.processChanges,
	}
	t.TrackChanges()
	return t
}

// WriteTxnRestore gives a write transaction for Restore, which replaces all
// the data of the store. The index is zero, because a restore writes values
// from many indexes. The transaction publishes no change events.
func (c *changeTrackerDB) WriteTxnRestore() *txn {
	t := &txn{
		Txn:   c.db.Txn(true),
		Index: 0,
	}

	// Record the changes, so that the usage data is correct.
	t.TrackChanges()
	return t
}

// prePublishFuncType makes the change events of a transaction before it
// commits.
type prePublishFuncType func(tx ReadTxn, changes Changes) ([]stream.Event, error) // semscope: allow(NASA-P10-09) a test sets a different function.

// publishFuncType sends the change events to the subscribers.
//
//go:generate mockery --name publishFuncType --inpackage --testonly
type publishFuncType func(events []stream.Event) // semscope: allow(NASA-P10-09) a test sets a mock function.

// txn is a memdb.Txn that records its changes and sends them to the
// EventPublisher.
//
// txn.Defer cannot do this. Defer calls its function after the commit, and
// the function cannot give an error. So the store can lose an error, and
// then a change to the store has no change event.
type txn struct {
	*memdb.Txn
	// Index is the Raft index of the write. It is zero for a read-only or
	// a WriteTxnRestore transaction. The change events give it to the
	// subscribers.
	Index   uint64
	publish publishFuncType

	prePublish prePublishFuncType

	commitLock sync.Mutex
}

// Commit makes the change events, commits the memdb transaction, and then
// publishes the events.
//
// Unlike memdb.Txn.Commit, this function gives an error, and the caller must
// examine it. An error tells that the commit failed and the store did not
// change.
func (tx *txn) Commit() error {
	changes := Changes{
		Index:   tx.Index,
		Changes: tx.Changes(),
	}

	if len(changes.Changes) > 0 {
		if err := updateUsage(tx, changes); err != nil {
			return err
		}
	}

	// The lock keeps the events of concurrent transactions in order.
	tx.commitLock.Lock()
	defer tx.commitLock.Unlock()

	var events []stream.Event
	var err error

	// Make the events before the commit. After the commit, the changes of
	// the transaction are gone.
	if tx.prePublish != nil {
		events, err = tx.prePublish(tx.Txn, changes)
		if err != nil {
			return err
		}
	}

	tx.Txn.Commit()

	// A read-only or a WriteTxnRestore transaction has no publish
	// function and no events.
	if tx.publish != nil {
		tx.publish(events)
	}
	return nil
}

// The event topics of the state store.
const (
	EventTopicServiceHealth         = pbsubscribe.Topic_ServiceHealth
	EventTopicServiceHealthConnect  = pbsubscribe.Topic_ServiceHealthConnect
	EventTopicMeshConfig            = pbsubscribe.Topic_MeshConfig
	EventTopicServiceResolver       = pbsubscribe.Topic_ServiceResolver
	EventTopicIngressGateway        = pbsubscribe.Topic_IngressGateway
	EventTopicServiceIntentions     = pbsubscribe.Topic_ServiceIntentions
	EventTopicServiceDefaults       = pbsubscribe.Topic_ServiceDefaults
	EventTopicServiceList           = pbsubscribe.Topic_ServiceList
	EventTopicAPIGateway            = pbsubscribe.Topic_APIGateway
	EventTopicTCPRoute              = pbsubscribe.Topic_TCPRoute
	EventTopicHTTPRoute             = pbsubscribe.Topic_HTTPRoute
	EventTopicInlineCertificate     = pbsubscribe.Topic_InlineCertificate
	EventTopicBoundAPIGateway       = pbsubscribe.Topic_BoundAPIGateway
	EventTopicIPRateLimit           = pbsubscribe.Topic_IPRateLimit
	EventTopicSamenessGroup         = pbsubscribe.Topic_SamenessGroup
	EventTopicJWTProvider           = pbsubscribe.Topic_JWTProvider
	EventTopicFileSystemCertificate = pbsubscribe.Topic_FileSystemCertificate
)

// processDBChanges gives the change events of all the tables for the
// changes of a transaction.
func processDBChanges(tx ReadTxn, changes Changes) ([]stream.Event, error) {
	var events []stream.Event
	fns := []prePublishFuncType{
		aclChangeUnsubscribeEvent,
		caRootsChangeEvents,
		ServiceHealthEventsFromChanges,
		ServiceListUpdateEventsFromChanges,
		ConfigEntryEventsFromChanges,
	}
	for _, fn := range fns {
		e, err := fn(tx, changes)
		if err != nil {
			return nil, err
		}
		events = append(events, e...)
	}
	return events, nil
}
