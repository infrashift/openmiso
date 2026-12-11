// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package extensioncommon

import (
	"errors"
	"testing"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
)

// httpOnlyExtension fails on a filter chain without an HTTP connection
// manager, as an extension with an HTTP filter does.
type httpOnlyExtension struct {
	BasicExtensionAdapter
	patched int
}

func (e *httpOnlyExtension) PatchFilters(_ *RuntimeConfig, f []*envoy_listener_v3.Filter, _ bool) ([]*envoy_listener_v3.Filter, error) {
	for _, filter := range f {
		if filter.Name == "envoy.filters.network.http_connection_manager" {
			e.patched++
			return f, nil
		}
	}
	return f, errors.New("no HTTP connection manager")
}

// TestPatchListenerFilterChains_PermissiveMTLS checks that an extension does
// not patch the permissive mTLS filter chain of the public listener.
func TestPatchListenerFilterChains_PermissiveMTLS(t *testing.T) {
	t.Parallel()

	newListener := func(name string) *envoy_listener_v3.Listener {
		return &envoy_listener_v3.Listener{
			Name: name,
			FilterChains: []*envoy_listener_v3.FilterChain{
				{Filters: []*envoy_listener_v3.Filter{{Name: "envoy.filters.network.http_connection_manager"}}},
				{
					Name:    xdscommon.PermissiveMTLSFilterChainName,
					Filters: []*envoy_listener_v3.Filter{{Name: "envoy.filters.network.tcp_proxy"}},
				},
			},
		}
	}
	cfg := &RuntimeConfig{Kind: api.ServiceKindConnectProxy}

	ext := &httpOnlyExtension{}
	b := &BasicEnvoyExtender{Extension: ext}
	_, err := b.patchListenerFilterChains(cfg, newListener(xdscommon.PublicListenerName+":1.2.3.4:21000"), "public")
	require.NoError(t, err)
	require.Equal(t, 1, ext.patched)

	// Only the public listener has a permissive chain. A chain with this
	// name on another listener gets the patch.
	_, err = b.patchListenerFilterChains(cfg, newListener("other:1.2.3.4:21001"), "other")
	require.Error(t, err)
}
