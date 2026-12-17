// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// TestHandleUpdate_IngressGatewayConfig verifies that the snapshot follows the
// ingress-gateway config entry. A removed listener goes out of the snapshot,
// and a deleted entry removes the TLS settings, the defaults and the
// listeners. Before, the snapshot kept them until the proxy state restarted.
func TestHandleUpdate_IngressGatewayConfig(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	srcs := NewTestDataSources().ToDataSources()
	h := &handlerIngressGateway{handlerState: handlerState{
		stateConfig: stateConfig{
			logger:      logging.NewDiscard(),
			source:      &structs.QuerySource{Datacenter: "dc1"},
			dataSources: srcs,
		},
		serviceInstance: serviceInstance{
			kind:    structs.ServiceKindIngressGateway,
			service: "ingress",
			proxyID: ProxyID{ServiceID: structs.NewServiceID("ingress", nil)},
		},
		ch: make(chan UpdateEvent, 16),
	}}
	snap, err := h.initialize(ctx)
	require.NoError(t, err)

	send := func(entry structs.ConfigEntry) {
		t.Helper()
		require.NoError(t, h.handleUpdate(ctx, UpdateEvent{
			CorrelationID: gatewayConfigWatchID,
			Result:        &structs.ConfigEntryResponse{Entry: entry},
		}, &snap))
	}
	listener := func(port int) structs.IngressListener {
		return structs.IngressListener{Port: port, Protocol: "tcp"}
	}
	maxConn := uint32(10)

	send(&structs.IngressGatewayConfigEntry{
		Kind:      structs.IngressGateway,
		Name:      "ingress",
		TLS:       structs.GatewayTLSConfig{Enabled: true},
		Defaults:  &structs.IngressServiceConfig{MaxConnections: maxConn},
		Listeners: []structs.IngressListener{listener(8080), listener(8081)},
	})
	require.True(t, snap.IngressGateway.TLSConfig.Enabled)
	require.Equal(t, maxConn, snap.IngressGateway.Defaults.MaxConnections)
	require.Len(t, snap.IngressGateway.Listeners, 2)

	send(&structs.IngressGatewayConfigEntry{
		Kind:      structs.IngressGateway,
		Name:      "ingress",
		Listeners: []structs.IngressListener{listener(8080)},
	})
	require.False(t, snap.IngressGateway.TLSConfig.Enabled)
	require.Zero(t, snap.IngressGateway.Defaults.MaxConnections)
	require.Len(t, snap.IngressGateway.Listeners, 1)

	send(nil)
	require.True(t, snap.IngressGateway.GatewayConfigLoaded)
	require.Empty(t, snap.IngressGateway.Listeners)
	require.NotNil(t, snap.IngressGateway.Listeners)
}
