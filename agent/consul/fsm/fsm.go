// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package fsm is the finite state machine that Raft applies to the state
// store. It also writes and restores the snapshots of the state store.
package fsm

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/hashicorp/go-raftchunking"
	"github.com/hashicorp/raft"

	"github.com/hashicorp/go-msgpack/v2/codec"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// unboundCommand is a command method on the FSM, not yet bound to an FSM
// instance. commandTable gives the command for each message type.
//
// semscope: allow(NASA-P10-09) the apply table holds one method expression for each message type.
type unboundCommand func(c *FSM, buf []byte, index uint64) interface{}

// FSM is a finite state machine. Raft uses it to give strong
// consistency. It is outside the Server, so that the package
// does not show it to other packages.
type FSM struct {
	deps    Deps
	logger  *slog.Logger
	chunker *raftchunking.ChunkingFSM

	// apply comes from commandTable. It sends each apply operation to its
	// handler.
	apply map[structs.MessageType]unboundCommand

	// stateLock keeps outside callers of State() from a race with Restore().
	// Raft calls Restore(), which puts in a new state store. Raft
	// synchronizes all internal calls here, so they do not need to lock
	// this.
	stateLock sync.RWMutex
	state     *state.Store
}

// New makes a new FSM with a blank state.
//
// Deprecated: use NewFromDeps.
func New(gc *state.TombstoneGC, logger *slog.Logger) (*FSM, error) {
	newStateStore := func() *state.Store {
		return state.NewStateStore(gc)
	}
	return NewFromDeps(Deps{
		Logger:        logger,
		NewStateStore: newStateStore,
	}), nil
}

// Deps are dependencies used to construct the FSM.
type Deps struct {
	// Logger is the logger of the FSM. If it is nil, the FSM uses
	// slog.Default.
	Logger *slog.Logger
	// NewStateStore returns a state.Store that the FSM uses to make changes
	// to the state.
	// The FSM calls NewStateStore one time when it starts, and again each
	// time Restore() runs.
	//
	// semscope: allow(NASA-P10-09) the server gives the constructor of its state store.
	NewStateStore func() *state.Store

	Publisher *stream.EventPublisher
}

// NewFromDeps creates a new FSM from its dependencies.
func NewFromDeps(deps Deps) *FSM {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}

	fsm := &FSM{
		deps:   deps,
		logger: logging.Named(deps.Logger, logging.FSM),
		apply:  commandTable(),
		state:  deps.NewStateStore(),
	}

	fsm.chunker = raftchunking.NewChunkingFSM(fsm, nil)

	// Register the stream snapshot handlers if the deps have an event publisher.
	fsm.registerStreamSnapshotHandlers()

	return fsm
}

// ChunkingFSM returns the FSM that Raft uses. It puts the chunk FSM in a shim
// that knows the checkpoints of the LogStore verify.
func (c *FSM) ChunkingFSM() raft.FSM {
	// Wrap the chunker in a shim. This is not a ChunkingFSM any more but the only
	// caller of this passes it directly to Raft as a raft.FSM.
	return &logVerificationChunkingShim{chunker: c.chunker}
}

// State returns a handle to the current state.
func (c *FSM) State() *state.Store {
	c.stateLock.RLock()
	defer c.stateLock.RUnlock()
	return c.state
}

// Apply applies a Raft log entry to the state store. It implements raft.FSM.
func (c *FSM) Apply(log *raft.Log) interface{} {
	buf := log.Data
	msgType := structs.MessageType(buf[0])

	// Be careful here. The `ChunkingFSM` does not wrap us fully now, because
	// it cannot correctly process the checkpoints that verify the raft log.
	// So we must call the `ChunkingFSM` correctly when we need it.

	// Check if the FSM must ignore this message type when it does not know it.
	// With this, a developer can add new commands and select if older
	// versions can safely ignore the command, or if they must crash.
	ignoreUnknown := false
	if msgType&structs.IgnoreUnknownTypeFlag == structs.IgnoreUnknownTypeFlag {
		msgType &= ^structs.IgnoreUnknownTypeFlag
		ignoreUnknown = true
	}

	// Apply based on the dispatch table, if possible.
	if fn := c.apply[msgType]; fn != nil {
		return fn(c, buf[1:], log.Index)
	}

	// If the FSM cannot ignore the type, it must stop. If not, its state is
	// different from the state of the other servers.
	if !ignoreUnknown {
		c.logger.Error("failed to apply request: unknown message type", "type", msgType, "data", buf)
	}
	assert.That(ignoreUnknown, "the FSM knows each message type that it cannot ignore")
	c.logger.Warn("ignoring unknown message type, upgrade to newer version", "type", msgType)
	return nil
}

// Snapshot returns a snapshot of the state store and the chunk FSM. It
// implements raft.FSM.
func (c *FSM) Snapshot() (raft.FSMSnapshot, error) {
	defer func(start time.Time) {
		c.logger.Info("snapshot created", "duration", time.Since(start).String())
	}(time.Now())

	chunkState, err := c.chunker.CurrentState()
	if err != nil {
		return nil, err
	}

	return &snapshot{
		state:      c.state.Snapshot(),
		chunkState: chunkState,
	}, nil
}

// Restore reads the snapshot stream. If the restore succeeds, it replaces the
// current state store with a new one from the snapshot.
func (c *FSM) Restore(old io.ReadCloser) error {
	defer c.closeSnapshot(old)

	stateNew := c.deps.NewStateStore()

	// Set up a new restore transaction
	restore := stateNew.Restore()
	defer restore.Abort()

	if err := ReadSnapshot(old, c.restoreHandler(restore)); err != nil {
		return err
	}
	if err := restore.Commit(); err != nil {
		return err
	}
	c.swapState(stateNew)
	return nil
}

// closeSnapshot closes the snapshot reader of a restore.
func (c *FSM) closeSnapshot(r io.Closer) {
	if err := r.Close(); err != nil {
		c.logger.Warn("failed to close the snapshot", "error", err)
	}
}

// restoreHandler returns the ReadSnapshot handler of a restore. The handler
// restores the chunk FSM state and each record of the restorer table.
func (c *FSM) restoreHandler(restore *state.Restore) SnapshotHandler {
	restorers := restorerTable()
	return func(header *SnapshotHeader, msg structs.MessageType, dec *codec.Decoder) error {
		if msg == structs.ChunkingStateType {
			return c.restoreChunkState(dec)
		}
		if fn := restorers[msg]; fn != nil {
			return fn(header, restore, dec)
		}
		if msg >= 64 {
			return fmt.Errorf("msg type <%d> is not a known log entry. OpenMiso cannot restore it", msg)
		}
		return fmt.Errorf("unrecognized msg type %d", msg)
	}
}

// restoreChunkState decodes the state of the chunk FSM and restores it.
func (c *FSM) restoreChunkState(dec *codec.Decoder) error {
	chunkState := &raftchunking.State{
		ChunkMap: make(raftchunking.ChunkMap),
	}
	if err := dec.Decode(chunkState); err != nil {
		return err
	}
	return c.chunker.RestoreState(chunkState)
}

// swapState puts in the restored state store and abandons the old one.
func (c *FSM) swapState(stateNew *state.Store) {
	// External code can call State() at the same time, so we must synchronize
	// here to swap in the new state store atomically.
	c.stateLock.Lock()
	stateOld := c.state
	c.state = stateNew

	// Tell the EventPublisher to reset all watches of these topics. A new state
	// store can have lower indexes and different data.
	//
	// Do this while we hold the state lock, to prevent a race. If we did this
	// after the locked section, a new stream could start between the two steps.
	// That stream could get a snapshot from the cache with old data, and then get
	// events for new data. To prevent that, we refresh the topics while we hold
	// the lock. Then all subscriptions to topics for FSM events see the new data.
	if c.deps.Publisher != nil {
		for _, topic := range []stream.Topic{
			state.EventTopicServiceHealth,
			state.EventTopicServiceHealthConnect,
			state.EventTopicCARoots,
		} {
			err := c.deps.Publisher.RefreshTopic(topic)
			assert.That(err == nil, "NewFromDeps registers a snapshot handler for each refreshed topic")
		}
	}
	c.stateLock.Unlock()

	// Tell the old state store that we do not use it now. We discard it, so
	// the queries that wait on it do not see changes. This signal wakes them.
	stateOld.Abandon()
}

// SnapshotHandler processes one record of a snapshot. ReadSnapshot calls it
// for each record.
//
// semscope: allow(NASA-P10-09) each caller of ReadSnapshot gives its own handler.
type SnapshotHandler func(header *SnapshotHeader, msg structs.MessageType, dec *codec.Decoder) error

// ReadSnapshot decodes each message type and calls the handler to process
// each message type individually.
func ReadSnapshot(r io.Reader, handler SnapshotHandler) error {
	// Create a decoder
	dec := codec.NewDecoder(r, structs.MsgpackHandle)

	// Read in the header
	var header SnapshotHeader
	if err := dec.Decode(&header); err != nil {
		return err
	}

	// Populate the new state
	var msgType [1]byte
	// semscope: allow(NASA-P10-02) the loop reads the snapshot stream until it ends or a read fails
	for {
		// Read the message type
		_, err := r.Read(msgType[:])
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}

		// Decode
		msg := structs.MessageType(msgType[0])

		if err := handler(&header, msg, dec); err != nil {
			return err
		}
	}
}

// snapshotFunc reads the snapshot of one event topic from a state store.
//
// semscope: allow(NASA-P10-09) the topic table holds one method expression of state.Store for each topic.
type snapshotFunc func(s *state.Store, req stream.SubscribeRequest, buf stream.SnapshotAppender) (uint64, error)

// topicSnapshot is the snapshot function of one event topic.
type topicSnapshot struct {
	topic    stream.Topic
	snapshot snapshotFunc
	// wildcard tells if a client can subscribe to the topic with a wildcard.
	wildcard bool
}

// topicSnapshots returns the snapshot function of each event topic that the
// FSM publishes.
func topicSnapshots() []topicSnapshot {
	return []topicSnapshot{
		{state.EventTopicServiceHealth, (*state.Store).ServiceHealthSnapshot, false},
		{state.EventTopicServiceHealthConnect, (*state.Store).ServiceHealthSnapshot, false},
		{state.EventTopicCARoots, (*state.Store).CARootsSnapshot, false},
		{state.EventTopicMeshConfig, (*state.Store).MeshConfigSnapshot, true},
		{state.EventTopicServiceResolver, (*state.Store).ServiceResolverSnapshot, true},
		{state.EventTopicIngressGateway, (*state.Store).IngressGatewaySnapshot, true},
		{state.EventTopicServiceIntentions, (*state.Store).ServiceIntentionsSnapshot, true},
		{state.EventTopicServiceList, (*state.Store).ServiceListSnapshot, true},
		{state.EventTopicServiceDefaults, (*state.Store).ServiceDefaultsSnapshot, true},
		{state.EventTopicAPIGateway, (*state.Store).APIGatewaySnapshot, true},
		{state.EventTopicInlineCertificate, (*state.Store).InlineCertificateSnapshot, true},
		{state.EventTopicFileSystemCertificate, (*state.Store).FileSystemCertificateSnapshot, true},
		{state.EventTopicHTTPRoute, (*state.Store).HTTPRouteSnapshot, true},
		{state.EventTopicTCPRoute, (*state.Store).TCPRouteSnapshot, true},
		{state.EventTopicBoundAPIGateway, (*state.Store).BoundAPIGatewaySnapshot, true},
		{state.EventTopicIPRateLimit, (*state.Store).IPRateLimiterSnapshot, true},
		{state.EventTopicSamenessGroup, (*state.Store).SamenessGroupSnapshot, true},
		{state.EventTopicJWTProvider, (*state.Store).JWTProviderSnapshot, true},
	}
}

// registerStreamSnapshotHandlers registers a snapshot handler for each event
// topic with the event publisher, if the deps have one.
func (c *FSM) registerStreamSnapshotHandlers() {
	if c.deps.Publisher == nil {
		return
	}
	for _, ts := range topicSnapshots() {
		fn := ts.snapshot
		err := c.deps.Publisher.RegisterHandler(ts.topic, func(req stream.SubscribeRequest, buf stream.SnapshotAppender) (uint64, error) {
			return fn(c.State(), req, buf)
		}, ts.wildcard)
		assert.That(err == nil, "each event topic has one snapshot handler")
	}
}
