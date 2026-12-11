// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

func TestIsEnvoyEscapeHatchKey(t *testing.T) {
	t.Parallel()

	for key, want := range map[string]bool{
		"envoy_public_listener_json":       true,
		"envoy_local_cluster_json":         true,
		"envoy_local_cluſter_json":         true, // U+017F folds to "s"
		"ENVOY-PUBLIC-LISTENER-JSON":       true,
		"EnvoyListenerJSON":                true,
		"envoy_cluster_json":               true,
		"PublicListenerJSON":               true,
		"envoy_bootstrap_json_tpl":         true,
		"envoy_extra_static_clusters_json": true,
		"envoy_tracing_json":               true,
		"protocol":                         false,
		"envoy_stats_bind_addr":            false,
		"envoy_dns_discovery_type":         false,
		"local_connect_timeout_ms":         false,
		"json":                             false,
	} {
		require.Equal(t, want, IsEnvoyEscapeHatchKey(key), key)
	}
}

func TestNodeService_HasEnvoyOverride(t *testing.T) {
	t.Parallel()

	var nilService *NodeService
	require.False(t, nilService.HasEnvoyOverride())

	svc := &NodeService{Kind: ServiceKindConnectProxy, Service: "web-proxy"}
	svc.Proxy.Config = map[string]interface{}{"protocol": "http"}
	svc.Proxy.Upstreams = Upstreams{{DestinationName: "db", Config: map[string]interface{}{"connect_timeout_ms": 5}}}
	require.False(t, svc.HasEnvoyOverride())

	svc.Proxy.Upstreams[0].Config["EnvoyClusterJSON"] = "{}"
	require.True(t, svc.HasEnvoyOverride())

	delete(svc.Proxy.Upstreams[0].Config, "EnvoyClusterJSON")
	svc.Proxy.Config["envoy_public_listener_json"] = "{}"
	require.True(t, svc.HasEnvoyOverride())

	delete(svc.Proxy.Config, "envoy_public_listener_json")
	require.False(t, svc.HasEnvoyOverride())
	svc.Proxy.EnvoyExtensions = []EnvoyExtension{{Name: "builtin/lua"}}
	require.True(t, svc.HasEnvoyOverride())
}

// TestNodeService_VetEnvoyOverride checks that an Envoy escape hatch or extension
// needs mesh:write, and that service:write is not enough.
func TestNodeService_VetEnvoyOverride(t *testing.T) {
	t.Parallel()

	serviceWrite := newTestAuthz(t, `service "web-proxy" { policy = "write" }`)
	meshWrite := newTestAuthz(t, `service "web-proxy" { policy = "write" } mesh = "write"`)
	var authzContext acl.AuthorizerContext

	svc := &NodeService{Kind: ServiceKindConnectProxy, Service: "web-proxy"}
	svc.Proxy.Config = map[string]interface{}{"protocol": "http"}
	require.NoError(t, svc.VetEnvoyOverride(serviceWrite, &authzContext))

	svc.Proxy.Config["envoy_local_cluſter_json"] = "{}"
	err := svc.VetEnvoyOverride(serviceWrite, &authzContext)
	require.True(t, acl.IsErrPermissionDenied(err), "got %v", err)
	require.NoError(t, svc.VetEnvoyOverride(meshWrite, &authzContext))
}

func TestServiceConfigEntry_CanWrite_EnvoyEscapeHatch(t *testing.T) {
	t.Parallel()

	serviceWrite := newTestAuthz(t, `service "web" { policy = "write" }`)
	meshWrite := newTestAuthz(t, `service "web" { policy = "write" } mesh = "write"`)

	entry := &ServiceConfigEntry{
		Kind: ServiceDefaults,
		Name: "web",
		UpstreamConfig: &UpstreamConfiguration{
			Defaults: &UpstreamConfig{ConnectTimeoutMs: 100},
		},
	}
	require.NoError(t, entry.CanWrite(serviceWrite))

	entry.UpstreamConfig.Overrides = []*UpstreamConfig{{Name: "db", EnvoyListenerJSON: "{}"}}
	require.True(t, acl.IsErrPermissionDenied(entry.CanWrite(serviceWrite)))
	require.NoError(t, entry.CanWrite(meshWrite))

	entry.UpstreamConfig.Overrides = nil
	entry.UpstreamConfig.Defaults.EnvoyClusterJSON = "{}"
	require.True(t, acl.IsErrPermissionDenied(entry.CanWrite(serviceWrite)))

	entry.UpstreamConfig.Defaults.EnvoyClusterJSON = ""
	require.NoError(t, entry.CanWrite(serviceWrite))
	entry.EnvoyExtensions = EnvoyExtensions{{Name: "builtin/property-override"}}
	require.True(t, acl.IsErrPermissionDenied(entry.CanWrite(serviceWrite)))
	require.NoError(t, entry.CanWrite(meshWrite))
}
