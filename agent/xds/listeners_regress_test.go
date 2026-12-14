// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// TestListeners_BadGatewayConfigValue makes sure that a gateway config value
// with a wrong type gives only a warning. Before the fix, an ingress gateway
// returned the parse error, and it got no listeners.
func TestListeners_BadGatewayConfigValue(t *testing.T) {
	snap := proxycfg.TestConfigSnapshotIngressGateway(t, true, "tcp", "simple",
		func(ns *structs.NodeService) {
			ns.Proxy.Config = map[string]interface{}{"connect_timeout_ms": "not-a-number"}
		}, nil, nil)

	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	listeners, err := g.listenersFromSnapshot(snap)
	require.NoError(t, err)
	require.NotEmpty(t, listeners)
}

// TestListeners_FinalizeReturnsError makes sure that the public listener does
// not go out without its RBAC filter and TLS context. Before the fix,
// finalizePublicListenerFromConfig returned nil when an inject step failed.
func TestListeners_FinalizeReturnsError(t *testing.T) {
	// The TLS context of a public listener is only for a connect proxy or a
	// mesh gateway. So the inject step fails for an ingress gateway.
	snap := proxycfg.TestConfigSnapshotIngressGateway(t, true, "tcp", "simple", nil, nil, nil)
	l := &envoy_listener_v3.Listener{
		FilterChains: []*envoy_listener_v3.FilterChain{{}},
	}

	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	err := g.finalizePublicListenerFromConfig(l, snap, true)
	require.Error(t, err)
	require.Nil(t, l.FilterChains[0].TransportSocket)
}
