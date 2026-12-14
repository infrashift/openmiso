// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package local

import (
	"context"
	"log/slog"
	"time"

	"github.com/infrashift/openmiso/agent/local"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/token"
	"github.com/infrashift/openmiso/logging"
)

const source proxycfg.ProxySource = "local"

// SyncConfig contains the dependencies required by Sync.
type SyncConfig struct {
	// Manager is the proxycfg Manager that gets the proxy services.
	Manager ConfigManager

	// State is the local state of the agent. Sync watches it for proxy services.
	State *local.State

	// Tokens gives the fallback ACL token for a service that has no token.
	Tokens *token.Store

	// NodeName is the name of the local agent node.
	NodeName string

	// Logger writes the log messages.
	Logger *slog.Logger

	// ResyncFrequency is how often to do a resync and recreate any terminated
	// watches.
	ResyncFrequency time.Duration
}

// Sync watches the local state of the agent. It registers and deregisters the
// services with the proxycfg Manager before a proxy starts an xDS stream. So
// the services are ready immediately.
//
// It runs until the context ends, so call it in its own goroutine.
//
// Note: a proxy service of the local state always replaces the same service
// from other sources (for example the catalog).
func Sync(ctx context.Context, cfg SyncConfig) {
	// A buffer of one item is enough. The channel carries no data, so it is
	// "level triggered", and no data can get lost.
	stateCh := make(chan struct{}, 1)

	cfg.State.Notify(stateCh)
	defer cfg.State.StopNotify(stateCh)

	var resyncCh <-chan time.Time
	// semscope: allow(NASA-P10-02) the loop runs until ctx ends
	for {
		sync(ctx, cfg)

		if resyncCh == nil && cfg.ResyncFrequency > 0 {
			resyncCh = time.After(cfg.ResyncFrequency)
		}

		select {
		case <-stateCh:
			// Wait for a state change.
		case <-resyncCh:
			resyncCh = nil
		case <-ctx.Done():
			return
		}
	}
}

func sync(ctx context.Context, cfg SyncConfig) {
	logging.Trace(ctx, cfg.Logger, "syncing proxy services from local state")

	services := cfg.State.AllServices()

	// Register all the proxy services of the local state.
	for sid, svc := range services {
		if !svc.Kind.IsProxy() {
			continue
		}

		// Use the token of the service register, else the default user token.
		// This token must match the token of the xDS request for this data.
		tok := cfg.State.ServiceToken(sid)
		if tok == "" {
			tok = cfg.Tokens.UserToken()
		}

		id := proxycfg.ProxyID{
			ServiceID: sid,
			NodeName:  cfg.NodeName,

			// Note: this code does not set Token *on purpose*. All the watches
			// of local services use the same ACL token, whatever the token of the
			// xDS stream. The xDS server checks its token before the watch starts.
			Token: "",
		}

		// TODO(banks): decide when to set the defaults. For example, almost each
		// sidecar needs Proxy.LocalServicePort. Its default is the port of the
		// sidecar service, but only when that service is already registered.
		// After this point, the code does not have enough context to know that.
		// So set it here, or during the register of the proxy service. The
		// Sidecar Service does it for now. Verify that this is always true.
		err := cfg.Manager.Register(id, svc, source, tok, true)
		if err != nil {
			cfg.Logger.Error("failed to watch proxy service",
				"service", sid.String(),
				"error", err,
			)
		}
	}

	// Deregister the proxies that are not in the local state.
	for _, proxyID := range cfg.Manager.RegisteredProxies(source) {
		if _, ok := services[proxyID.ServiceID]; !ok {
			cfg.Manager.Deregister(proxyID, source)
		}
	}
}

// ConfigManager is the part of proxycfg.Manager that Sync and ConfigSource
// use.
//
//go:generate mockery --name ConfigManager --inpackage
type ConfigManager interface {
	Watch(id proxycfg.ProxyID) (<-chan *proxycfg.ConfigSnapshot, proxycfg.CancelFunc)
	Register(proxyID proxycfg.ProxyID, service *structs.NodeService, source proxycfg.ProxySource, token string, overwrite bool) error
	Deregister(proxyID proxycfg.ProxyID, source proxycfg.ProxySource)
	RegisteredProxies(source proxycfg.ProxySource) []proxycfg.ProxyID
}
