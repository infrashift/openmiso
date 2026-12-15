// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package catalog registers the proxy services of the catalog with the
// proxycfg Manager when the xDS server asks for them.
package catalog

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/grpc-external/limiter"
	"github.com/infrashift/openmiso/agent/local"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

const source proxycfg.ProxySource = "catalog"

// ConfigSource wraps a proxycfg.Manager. When the xDS server asks for a
// service, ConfigSource registers the service of the catalog with it.
type ConfigSource struct {
	Config

	mu      sync.Mutex
	watches map[proxycfg.ProxyID]*watch

	shutdownCh chan struct{}

	// logCtx is the context of the trace lines of the methods with no context.
	logCtx context.Context
}

type watch struct {
	numWatchers int // guarded by ConfigSource.mu.
	closeCh     chan chan struct{}
}

// NewConfigSource creates a ConfigSource with the given configuration.
func NewConfigSource(cfg *Config) *ConfigSource {
	return &ConfigSource{
		Config:     *cfg,
		watches:    make(map[proxycfg.ProxyID]*watch),
		shutdownCh: make(chan struct{}),
		logCtx:     context.Background(),
	}
}

// Watch wraps the proxycfg.Manager. When the xDS server asks for a service, it
// registers the service of the catalog with the manager.
func (m *ConfigSource) Watch(serviceID structs.ServiceID, nodeName, token string) (<-chan *proxycfg.ConfigSnapshot, limiter.SessionTerminatedChan, proxycfg.CancelFunc, error) {
	// For a service of the local agent, use the LocalConfigSource, not the
	// catalog.
	if nodeName == m.NodeName && m.LocalState.ServiceExists(serviceID) {
		return m.LocalConfigSource.Watch(serviceID, nodeName, token)
	}

	// Begin a session with the xDS session concurrency limiter.
	//
	// We do this here rather than in the xDS server because we don't want to apply
	// the limit to services from the LocalConfigSource.
	//
	// See: https://github.com/hashicorp/consul/issues/15753
	session, err := m.SessionLimiter.BeginSession()
	if err != nil {
		return nil, nil, nil, err
	}

	proxyID := proxycfg.ProxyID{
		ServiceID: serviceID,
		NodeName:  nodeName,
		Token:     token,
	}

	// Start the watch on the real proxycfg Manager.
	snapCh, cancelWatch := m.Manager.Watch(proxyID)

	// Wrap cancelWatch with the cleanup of the watch record. The caller must hold m.mu.
	var cancelOnce sync.Once
	cancel := func() {
		cancelOnce.Do(func() {
			cancelWatch()
			m.cleanup(&proxyID)
			session.End()
		})
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	w, ok := m.watches[proxyID]
	if ok {
		w.numWatchers++
	} else {
		w = &watch{closeCh: make(chan chan struct{}), numWatchers: 1}
		m.watches[proxyID] = w

		if err := m.startSync(w.closeCh, &proxyID); err != nil {
			delete(m.watches, proxyID)
			cancelWatch()
			session.End()
			return nil, nil, nil, err
		}
	}

	return snapCh, session.Terminated(), cancel, nil
}

// Shutdown stops all the sync goroutines of the config source.
func (m *ConfigSource) Shutdown() {
	close(m.shutdownCh)
}

// syncRetryDelay is the time between two fetches of a proxy service after a
// fetch error.
const syncRetryDelay = 5 * time.Second

// startSync reads a service from the catalog tables of the state store and
// registers it with the proxycfg Manager. Then a goroutine watches the
// service and registers it again after each change. The goroutine runs until
// a signal comes on closeCh. Then it deregisters the service.
//
// When the first fetch or register fails, startSync returns the error and
// starts no goroutine.
func (m *ConfigSource) startSync(closeCh <-chan chan struct{}, proxyID *proxycfg.ProxyID) error {
	s := &syncer{
		m:       m,
		proxyID: *proxyID,
		closeCh: closeCh,
		logger: m.Logger.With(
			"proxy_service_id", proxyID.String(),
			"node", proxyID.NodeName,
		),
	}
	logging.Trace(m.logCtx, s.logger, "syncing catalog service")

	ws, err := s.fetchAndRegister(m.logCtx)
	if err != nil {
		// Only the error of the first fetch goes to the xDS server, which ends
		// the stream immediately. There is no way to give the later errors to
		// the xDS server. A sum type of a snapshot or an error can do it, but a
		// query that succeeds one time rarely fails later. So the later errors
		// go only to the log, and the watchers keep their last snapshot.
		return err
	}
	go s.loop(ws)
	return nil
}

// syncer keeps one proxy service of the catalog registered with the proxycfg
// Manager.
type syncer struct {
	m       *ConfigSource
	proxyID proxycfg.ProxyID
	closeCh <-chan chan struct{}
	logger  *slog.Logger
}

// fetchAndRegister reads the proxy service, merges it with the central
// config and registers it. It returns the watch set of the reads. When the
// catalog does not have the service, it deregisters the service.
func (s *syncer) fetchAndRegister(ctx context.Context) (memdb.WatchSet, error) {
	store := s.m.GetStore()
	ws := memdb.NewWatchSet()

	// When a snapshot restore abandons the store, the watch fires, and the
	// loop registers the service again.
	ws.Add(store.AbandonCh())

	proxyID := s.proxyID
	_, ns, err := store.NodeService(ws, proxyID.NodeName, proxyID.ID, &proxyID.EnterpriseMeta, structs.DefaultPeerKeyword)
	switch {
	case err != nil:
		s.logger.Error("failed to read service from state store", "error", err.Error())
		return nil, err
	case ns == nil:
		s.m.Manager.Deregister(proxyID, source)
		logging.Trace(ctx, s.logger, "service does not exist in catalog, de-registering it with proxycfg manager")
		return ws, nil
	case !ns.Kind.IsProxy():
		kindErr := errors.New("service must be a sidecar proxy or gateway")
		s.logger.Error(kindErr.Error())
		return nil, kindErr
	}

	_, ns, err = configentry.MergeNodeServiceWithCentralConfig(ws, store, ns, s.logger)
	if err != nil {
		s.logger.Error("failed to merge with central config", "error", err.Error())
		return nil, err
	}

	if err = s.m.Manager.Register(proxyID, ns, source, proxyID.Token, false); err != nil {
		s.logger.Error("failed to register service", "error", err.Error())
		return nil, err
	}
	return ws, nil
}

// loop registers the service again after each change of ws. A failed fetch
// sets retryCh. Then ws is nil, and the loop fetches again when the timer
// fires. A nil channel blocks.
func (s *syncer) loop(ws memdb.WatchSet) {
	// The cancel on return stops the goroutine that WatchCh starts.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var retryCh <-chan time.Time
	// semscope: allow(NASA-P10-02) the loop runs until all watchers go away or the source shuts down
	for {
		if !s.wait(ctx, ws, retryCh) {
			return
		}
		var err error
		ws, err = s.fetchAndRegister(ctx)
		retryCh = nil
		if err != nil {
			// Do not return. cleanup sends on closeCh while it holds m.mu,
			// so this goroutine must receive it. Before, a return here
			// blocked cleanup and each later Watch.
			ws = nil
			retryCh = time.After(syncRetryDelay)
		}
	}
}

// wait blocks until ws changes or retryCh fires, and then returns true. It
// returns false when the loop must stop: all the watchers went away or the
// source shuts down.
func (s *syncer) wait(ctx context.Context, ws memdb.WatchSet, retryCh <-chan time.Time) bool {
	var watchCh <-chan error
	if ws != nil {
		watchCh = ws.WatchCh(ctx)
	}
	select {
	case err := <-watchCh:
		// The error comes only when ctx ends, which occurs only on return.
		if err != nil {
			logging.Trace(ctx, s.logger, "watch set stopped", "error", err)
		}
		// A change occurred, so run the query again. Each other case returns
		// false, and the loop cancels the context of WatchCh.
		return true
	case <-retryCh:
		// Fetch again after an error.
		return true
	case doneCh := <-s.closeCh:
		// All the watchers (xDS streams) of this service went away, so free
		// its resources.
		//
		// TODO(agentless): wait for a short grace period before the
		// deregister, so that the clients can connect again after a network
		// fault.
		logging.Trace(ctx, s.logger, "de-registering service with proxycfg manager because all watchers have gone away")
		s.m.Manager.Deregister(s.proxyID, source)
		close(doneCh)
		return false
	case <-s.m.shutdownCh:
		// The manager shuts down, so stop the goroutine.
		return false
	}
}

// cleanup decrements the watchers counter for the given proxy, and if it has
// reached zero, stops the sync goroutine (and de-registers the service).
func (m *ConfigSource) cleanup(id *proxycfg.ProxyID) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h := m.watches[*id]
	h.numWatchers--

	if h.numWatchers == 0 {
		// Wait until the sync goroutine closes doneCh. Then this function holds
		// the lock until after the deregister. This stops a race: another sync
		// goroutine can start for the service, and the deregister can undo its
		// register.
		//
		// This cannot deadlock, because closeCh has no buffer. The send
		// succeeds only when the sync goroutine can receive, and that goroutine
		// always closes doneCh.
		doneCh := make(chan struct{})
		select {
		case h.closeCh <- doneCh:
			<-doneCh
		case <-m.shutdownCh:
			// ConfigSource shuts down, so the goroutine stops also.
		}

		delete(m.watches, *id)
	}
}

// Config holds the dependencies of a ConfigSource.
type Config struct {
	// NodeName is the name of the local agent node.
	NodeName string

	// Manager is the proxycfg Manager that gets the proxy services.
	Manager ConfigManager

	// LocalState is the local state of the agent. It tells if a proxy is a
	// local service.
	LocalState *local.State

	// LocalConfigSource configures the proxies of the local state of the agent.
	LocalConfigSource Watcher

	// GetStore gives the state store of the server.
	GetStore func() Store // semscope: allow(NASA-P10-09) the agent and the tests give the store function.

	// Logger writes the log messages.
	Logger *slog.Logger

	// SessionLimiter applies the limits of concurrent xDS sessions.
	SessionLimiter SessionLimiter
}

// ConfigManager is the part of proxycfg.Manager that ConfigSource uses.
//
//go:generate mockery --name ConfigManager --inpackage
type ConfigManager interface {
	Watch(req proxycfg.ProxyID) (<-chan *proxycfg.ConfigSnapshot, proxycfg.CancelFunc)
	Register(proxyID proxycfg.ProxyID, service *structs.NodeService, source proxycfg.ProxySource, token string, overwrite bool) error
	Deregister(proxyID proxycfg.ProxyID, source proxycfg.ProxySource)
}

// Store is the part of the state store that ConfigSource reads.
type Store interface {
	NodeService(ws memdb.WatchSet, nodeName string, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeService, error)
	ReadResolvedServiceConfigEntries(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, upstreamIDs []structs.ServiceID, proxyMode structs.ProxyMode) (uint64, *configentry.ResolvedServiceConfigSet, error)
	AbandonCh() <-chan struct{}
}

// Watcher watches the config snapshots of a proxy service.
//
//go:generate mockery --name Watcher --inpackage
type Watcher interface {
	Watch(proxyID structs.ServiceID, nodeName, token string) (<-chan *proxycfg.ConfigSnapshot, limiter.SessionTerminatedChan, proxycfg.CancelFunc, error)
}

// SessionLimiter limits the number of concurrent xDS sessions.
//
//go:generate mockery --name SessionLimiter --inpackage
type SessionLimiter interface {
	BeginSession() (limiter.Session, error)
}
