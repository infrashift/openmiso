// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestStore_ConfigEntry_RewriteHTTPProxyDefaults checks a second write of the
// same proxy-defaults with the http protocol. A router and an ingress gateway
// use that protocol, and the write must succeed.
func TestStore_ConfigEntry_RewriteHTTPProxyDefaults(t *testing.T) {
	s := testConfigStateStore(t)
	proxyDefaults := func() *structs.ProxyConfigEntry {
		return &structs.ProxyConfigEntry{
			Kind:   structs.ProxyDefaults,
			Name:   structs.ProxyConfigGlobal,
			Config: map[string]interface{}{"protocol": "http"},
		}
	}
	require.NoError(t, s.EnsureConfigEntry(1, proxyDefaults()))
	require.NoError(t, s.EnsureConfigEntry(2, &structs.ServiceRouterConfigEntry{
		Kind: structs.ServiceRouter,
		Name: "web",
		Routes: []structs.ServiceRoute{{
			Match:       &structs.ServiceRouteMatch{HTTP: &structs.ServiceRouteHTTPMatch{PathPrefix: "/admin"}},
			Destination: &structs.ServiceRouteDestination{Service: "admin"},
		}},
	}))
	require.NoError(t, s.EnsureConfigEntry(3, &structs.IngressGatewayConfigEntry{
		Kind: structs.IngressGateway,
		Name: "ingress",
		Listeners: []structs.IngressListener{{
			Port:     8080,
			Protocol: "http",
			Services: []structs.IngressService{{Name: "web"}},
		}},
	}))

	require.NoError(t, s.EnsureConfigEntry(4, proxyDefaults()))
}
