// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"

	"golang.org/x/time/rate"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/tlsutil"
)

// ProxyID is a handle on a proxy service instance that Manager tracks.
type ProxyID struct {
	structs.ServiceID

	// NodeName identifies the node of the proxy.
	NodeName string

	// Token keeps the watches of the same proxy with different ACL tokens
	// apart. This prevents security bugs by accident.
	//
	// Note: this can be different from the ACL token that Register gets for the
	// authorization. For example, the agent registers its local services before
	// the xDS stream starts, with a token that can differ from the stream token.
	Token string
}

// ProxySource identifies where a proxy service tracked by Manager came from,
// such as the agent's local state or the catalog. It prevents a source from a
// change to the registrations of another source.
type ProxySource string

// CancelFunc is the type of the function that cancels a watch.
//
// semscope: allow(NASA-P10-09) the caller of Watch gets this function to cancel the watch.
type CancelFunc func()

// Manager has an API to register proxy services. It controls the fetch and the
// refresh of the intentions, upstreams, discovery chain, certificates and
// other data.
//
// Consumers such as the xDS server can then subscribe to receive snapshots of
// this data whenever it changes.
//
// See package docs for more detail.
type Manager struct {
	ManagerConfig

	rateLimiter *rate.Limiter

	mu         sync.Mutex
	proxies    map[ProxyID]*state
	watchers   map[ProxyID]map[uint64]chan *ConfigSnapshot
	maxWatchID uint64
}

// ManagerConfig holds the required external dependencies for a Manager
// instance. Each field must have a valid value, else the manager panics. NewManager copies the ManagerConfig, so the caller can change it
// safely after the call.
type ManagerConfig struct {
	// DataSources contains the dependencies used to consume data used to configure
	// proxies.
	DataSources DataSources
	// Source describes the identity of the current agent. The prepared query
	// discovery uses it directly. It also gives the current Datacenter name to
	// the other request types. This is enough for now, and simpler than the
	// whole RuntimeConfig.
	Source *structs.QuerySource
	// DNSConfig is the agent's relevant DNS config for any proxies.
	DNSConfig DNSConfig
	// Logger is the logger of the agent.
	Logger          *slog.Logger
	TLSConfigurator *tlsutil.Configurator

	// IntentionDefaultAllow comes from the agent. The manager gives it to the
	// proxies that make their own intention decisions.
	IntentionDefaultAllow bool

	// UpdateRateLimit controls the rate of the config snapshots that the
	// manager sends after updates from the data sources. This enables us to reduce the
	// impact of updates to "global" resources (e.g. proxy-defaults and wildcard
	// intentions) that could otherwise saturate system resources, and cause Raft
	// or gossip instability.
	//
	// Defaults to rate.Inf (no rate limit).
	UpdateRateLimit rate.Limit
}

// NewManager constructs a Manager.
func NewManager(cfg *ManagerConfig) (*Manager, error) {
	if cfg.Source == nil || cfg.Logger == nil {
		return nil, errors.New("all ManagerConfig fields must be provided")
	}

	m := &Manager{
		ManagerConfig: *cfg,
		proxies:       make(map[ProxyID]*state),
		watchers:      make(map[ProxyID]map[uint64]chan *ConfigSnapshot),
	}
	if m.ManagerConfig.UpdateRateLimit == 0 {
		m.ManagerConfig.UpdateRateLimit = rate.Inf
	}
	m.rateLimiter = rate.NewLimiter(m.ManagerConfig.UpdateRateLimit, 1)
	return m, nil
}

// UpdateRateLimit returns the configured update rate limit (see ManagerConfig).
func (m *Manager) UpdateRateLimit() rate.Limit {
	return m.rateLimiter.Limit()
}

// SetUpdateRateLimit configures the update rate limit (see ManagerConfig).
func (m *Manager) SetUpdateRateLimit(l rate.Limit) {
	m.rateLimiter.SetLimit(l)
}

// RegisteredProxies returns a list of the proxies tracked by Manager, filtered
// by source.
func (m *Manager) RegisteredProxies(source ProxySource) []ProxyID {
	m.mu.Lock()
	defer m.mu.Unlock()

	proxies := make([]ProxyID, 0, len(m.proxies))
	for id, state := range m.proxies {
		if state.source != source {
			continue
		}
		proxies = append(proxies, id)
	}
	return proxies
}

// Register registers the given proxy service and starts to fetch its
// resources. A different source can have the service already. For example,
// the catalog has it, and then the server agent registers it locally. Then
// Register does not change the service, unless overwrite is true.
func (m *Manager) Register(id ProxyID, ns *structs.NodeService, source ProxySource, token string, overwrite bool) error { //nolint:gocritic // hugeParam: the method implements the ConfigManager interfaces and their generated mocks.
	m.mu.Lock()
	defer m.mu.Unlock()

	defer func() {
		if r := recover(); r != nil {
			m.Logger.Error("unexpected panic during service manager registration",
				"node", id.NodeName,
				"service", id.ServiceID,
				"message", r,
				"stacktrace", string(debug.Stack()),
			)
		}
	}()
	return m.register(&id, ns, source, token, overwrite)
}

func (m *Manager) register(id *ProxyID, ns *structs.NodeService, source ProxySource, token string, overwrite bool) error {
	state, ok := m.proxies[*id]
	if ok && !state.stoppedRunning() {
		if state.source != source && !overwrite {
			// Registered by a different source, leave as-is.
			return nil
		}

		if !state.Changed(ns, token) {
			// No change
			return nil
		}

		// This is an update of the proxy, so close its old state
		state.Close(false)
	}

	// TODO: move to a function that translates ManagerConfig->stateConfig
	stateConfig := stateConfig{
		logger:                m.Logger.With("service_id", id.String()),
		dataSources:           m.DataSources,
		source:                m.Source,
		dnsConfig:             m.DNSConfig,
		intentionDefaultAllow: m.IntentionDefaultAllow,
	}
	if m.TLSConfigurator != nil {
		stateConfig.serverSNIFn = m.TLSConfigurator.ServerSNI
	}

	var err error
	state, err = newState(id, ns, source, token, &stateConfig, m.rateLimiter)
	if err != nil {
		return err
	}

	if _, err = state.Watch(); err != nil {
		return err
	}
	m.proxies[*id] = state

	// Start a goroutine that waits for changes and broadcasts them to watchers.
	go m.notifyBroadcast(id, state)
	return nil
}

// Deregister removes the given proxy service, but only if the same source
// registered it.
func (m *Manager) Deregister(id ProxyID, source ProxySource) { //nolint:gocritic // hugeParam: the method implements the ConfigManager interfaces and their generated mocks.
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.proxies[id]
	if !ok {
		return
	}

	if state.source != source {
		return
	}

	// Close the state. Then the watch chan closes, and the goroutine that
	// Register started stops.
	state.Close(false)
	delete(m.proxies, id)

	// The watchers stay open here on purpose. There is no new config for them.
	// A close of their channels can look like an error that they must try
	// again. The watchers stop by themselves after some time, because their
	// proxy is gone. Then their watches go away.
}

func (m *Manager) notifyBroadcast(proxyID *ProxyID, state *state) {
	// Run until a defer in state.run closes ch.
	for snap := range state.snapCh {
		m.notify(&snap)
	}

	// If state.run exited because of an irrecoverable error, close all of the
	// watchers so that the consumers reconnect/retry at a higher level.
	if state.failed() {
		m.closeAllWatchers(proxyID)
	}
}

func (m *Manager) notify(snap *ConfigSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()

	watchers, ok := m.watchers[snap.ProxyID]
	if !ok {
		return
	}

	for _, ch := range watchers {
		m.deliverLatest(snap, ch)
	}
}

// deliverLatest delivers the snapshot to a watch chan. If the delivery blocks,
// it drains the chan and tries the delivery again. Then a slow consumer gets
// the latest config earlier. The caller MUST hold m.mu, because this function
// must be the only sender on ch.
func (m *Manager) deliverLatest(snap *ConfigSnapshot, ch chan *ConfigSnapshot) {
	// Send if chan is empty
	select {
	case ch <- snap:
		return
	default:
	}

	// Not empty, drain the chan of older snapshots and redeliver. Only this
	// goroutine sends on ch, so the chan holds at most cap(ch) snapshots.
	for range cap(ch) {
		select {
		case <-ch:
		default:
		}
	}

	// Now send again
	select {
	case ch <- snap:
		return
	default:
		// This is not possible, because m.mu makes this the only sender. But log
		// an error and drop the update, and do not panic.
		m.Logger.Error("failed to deliver ConfigSnapshot to proxy",
			"proxy", snap.ProxyID.String(),
		)
	}
}

// Watch registers a watch on a proxy. The proxy can be absent. Then Watch does
// not fail, but it delivers no updates until the proxy registers. If a valid
// snapshot is in memory, Watch delivers it immediately.
func (m *Manager) Watch(id ProxyID) (<-chan *ConfigSnapshot, CancelFunc) { //nolint:gocritic // hugeParam: the method implements the ConfigManager interfaces and their generated mocks.
	m.mu.Lock()
	defer m.mu.Unlock()

	// This buffer is necessary. Else the delivery of the current snapshot
	// below blocks immediately.
	ch := make(chan *ConfigSnapshot, 1)
	watchers, ok := m.watchers[id]
	if !ok {
		watchers = make(map[uint64]chan *ConfigSnapshot)
	}
	watchID := m.maxWatchID
	m.maxWatchID++
	watchers[watchID] = ch
	m.watchers[id] = watchers

	// Deliver the current snapshot immediately if there is one ready
	if state, ok := m.proxies[id]; ok {
		if snap := state.CurrentSnapshot(); snap != nil {
			// ch has a buffer, and no other code has it yet. So this is the only
			// writer, and the send cannot block or deadlock.
			ch <- snap
		}
	}

	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.closeWatchLocked(&id, watchID)
	}
}

func (m *Manager) closeAllWatchers(proxyID *ProxyID) {
	m.mu.Lock()
	defer m.mu.Unlock()

	watchers, ok := m.watchers[*proxyID]
	if !ok {
		return
	}

	for watchID := range watchers {
		m.closeWatchLocked(proxyID, watchID)
	}
}

// closeWatchLocked removes the state of a single watcher. The caller must
// hold the lock.
func (m *Manager) closeWatchLocked(proxyID *ProxyID, watchID uint64) {
	if watchers, ok := m.watchers[*proxyID]; ok {
		if ch, ok := watchers[watchID]; ok {
			delete(watchers, watchID)
			close(ch)
			if len(watchers) == 0 {
				delete(m.watchers, *proxyID)
			}
		}
	}
}

// Close removes all state and stops all the goroutines.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Close all current watchers first
	for proxyID, watchers := range m.watchers {
		for watchID := range watchers {
			m.closeWatchLocked(&proxyID, watchID)
		}
	}

	// Then close all states
	for proxyID, state := range m.proxies {
		state.Close(false)
		delete(m.proxies, proxyID)
	}
	return nil
}
