// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestApplyRequestNormalization_Defaults checks that the zero value turns on
// each normalization that the L7 intentions need (CVE-2024-10005).
func TestApplyRequestNormalization_Defaults(t *testing.T) {
	t.Parallel()

	var hcm envoy_http_v3.HttpConnectionManager
	applyRequestNormalization(&hcm, &structs.RequestNormalizationMeshConfig{})

	require.True(t, hcm.GetNormalizePath().GetValue())
	require.True(t, hcm.GetMergeSlashes())
	require.Equal(t, envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_REDIRECT, hcm.GetPathWithEscapedSlashesAction())
	require.Nil(t, hcm.GetCommonHttpProtocolOptions())
}

func TestApplyRequestNormalization_OptOut(t *testing.T) {
	t.Parallel()

	hcm := envoy_http_v3.HttpConnectionManager{
		CommonHttpProtocolOptions: &envoy_core_v3.HttpProtocolOptions{MaxHeadersCount: makeUint32Value(50)},
	}
	applyRequestNormalization(&hcm, &structs.RequestNormalizationMeshConfig{
		InsecureDisablePathNormalization: true,
		InsecureKeepRepeatedSlashes:      true,
		PathWithEscapedSlashesAction:     structs.PathWithEscapedSlashesKeepUnchanged,
		HeadersWithUnderscoresAction:     structs.HeadersWithUnderscoresRejectRequest,
	})

	require.False(t, hcm.GetNormalizePath().GetValue())
	require.False(t, hcm.GetMergeSlashes())
	require.Equal(t, envoy_http_v3.HttpConnectionManager_KEEP_UNCHANGED, hcm.GetPathWithEscapedSlashesAction())
	opts := hcm.GetCommonHttpProtocolOptions()
	require.Equal(t, envoy_core_v3.HttpProtocolOptions_REJECT_REQUEST, opts.GetHeadersWithUnderscoresAction())
	require.Equal(t, uint32(50), opts.GetMaxHeadersCount().GetValue(), "the other options must stay")
}

func TestEscapedSlashesAction(t *testing.T) {
	t.Parallel()

	cases := map[string]envoy_http_v3.HttpConnectionManager_PathWithEscapedSlashesAction{
		"": envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_REDIRECT,
		structs.PathWithEscapedSlashesKeepUnchanged:       envoy_http_v3.HttpConnectionManager_KEEP_UNCHANGED,
		structs.PathWithEscapedSlashesRejectRequest:       envoy_http_v3.HttpConnectionManager_REJECT_REQUEST,
		structs.PathWithEscapedSlashesUnescapeAndRedirect: envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_REDIRECT,
		structs.PathWithEscapedSlashesUnescapeAndForward:  envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_FORWARD,
	}
	for in, want := range cases {
		require.Equal(t, want, escapedSlashesAction(in), "value %q", in)
	}
}

// TestInjectHTTPFilterOnFilterChains_Normalizes checks that a custom public
// listener also gets the normalization (CVE-2024-10005). The user listener
// turns off path normalization, and injectHTTPFilterOnFilterChains turns it
// on again.
func TestInjectHTTPFilterOnFilterChains_Normalizes(t *testing.T) {
	t.Parallel()

	userHCM := &envoy_http_v3.HttpConnectionManager{
		StatPrefix:    "public",
		NormalizePath: makeBoolValue(false),
	}
	hcmFilter, err := makeFilter(httpConnectionManagerNewName, userHCM)
	require.NoError(t, err)
	l := &envoy_listener_v3.Listener{
		FilterChains: []*envoy_listener_v3.FilterChain{{Filters: []*envoy_listener_v3.Filter{hcmFilter}}},
	}
	rbacFilter := &envoy_http_v3.HttpFilter{Name: "envoy.filters.http.rbac"}

	require.NoError(t, injectHTTPFilterOnFilterChains(l, rbacFilter, &structs.RequestNormalizationMeshConfig{}))

	var got envoy_http_v3.HttpConnectionManager
	tc, ok := l.FilterChains[0].Filters[0].ConfigType.(*envoy_listener_v3.Filter_TypedConfig)
	require.True(t, ok)
	require.NoError(t, tc.TypedConfig.UnmarshalTo(&got))
	require.Equal(t, "envoy.filters.http.rbac", got.HttpFilters[0].Name)
	require.True(t, got.GetNormalizePath().GetValue())
	require.True(t, got.GetMergeSlashes())
	require.Equal(t, envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_REDIRECT, got.GetPathWithEscapedSlashesAction())
}
