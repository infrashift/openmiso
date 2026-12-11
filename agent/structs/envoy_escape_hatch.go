// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/lib/assert"
)

// IsEnvoyEscapeHatchKey tells if a proxy config key sets raw Envoy
// configuration. The config decoders ignore the letter case, so the match
// uses the Unicode case fold. The match also ignores "_" and "-".
func IsEnvoyEscapeHatchKey(key string) bool {
	// The names have no "_" and no "-". The list has the key name and the Go
	// field name of each escape hatch, because the decoders accept both.
	names := [...]string{
		// Proxy config (agent/xds/config.go).
		"envoypubliclistenerjson", "publiclistenerjson",
		"envoylistenertracingjson", "listenertracingjson",
		"envoylocalclusterjson", "localclusterjson",
		// Upstream config (UpstreamConfig).
		"envoylistenerjson",
		"envoyclusterjson",
		// Bootstrap config (command/connect/envoy/bootstrap_config.go).
		"envoybootstrapjsontpl", "overridejsontpl",
		"envoyextrastaticclustersjson", "staticclustersjson",
		"envoyextrastaticlistenersjson", "staticlistenersjson",
		"envoyextrastatssinksjson", "statssinksjson",
		"envoystatsconfigjson", "statsconfigjson",
		"envoytracingjson", "tracingconfigjson",
	}
	normalized := strings.Map(func(r rune) rune {
		if r == '_' || r == '-' {
			return -1
		}
		return r
	}, key)
	for _, name := range names {
		if strings.EqualFold(normalized, name) {
			return true
		}
	}
	return false
}

// configHasEnvoyEscapeHatch tells if a key of the proxy config is an escape
// hatch.
func configHasEnvoyEscapeHatch(cfg map[string]interface{}) bool {
	for key := range cfg {
		if IsEnvoyEscapeHatchKey(key) {
			return true
		}
	}
	return false
}

// HasEnvoyOverride tells if the service changes the Envoy configuration of its
// proxy. An escape hatch in the proxy config or in an upstream config does
// this. An Envoy extension also does this.
func (s *NodeService) HasEnvoyOverride() bool {
	if s == nil {
		return false
	}
	if len(s.Proxy.EnvoyExtensions) > 0 || configHasEnvoyEscapeHatch(s.Proxy.Config) {
		return true
	}
	for i := range s.Proxy.Upstreams {
		if configHasEnvoyEscapeHatch(s.Proxy.Upstreams[i].Config) {
			return true
		}
	}
	return false
}

// HasEnvoyEscapeHatch tells if the defaults or an override of the upstream
// configuration sets raw Envoy configuration.
func (c *UpstreamConfiguration) HasEnvoyEscapeHatch() bool {
	if c == nil {
		return false
	}
	if c.Defaults.hasEnvoyEscapeHatch() {
		return true
	}
	for _, override := range c.Overrides {
		if override.hasEnvoyEscapeHatch() {
			return true
		}
	}
	return false
}

func (cfg *UpstreamConfig) hasEnvoyEscapeHatch() bool {
	return cfg != nil && (cfg.EnvoyListenerJSON != "" || cfg.EnvoyClusterJSON != "")
}

// VetEnvoyOverride returns an error if the service changes the Envoy
// configuration of its proxy and the token does not have mesh:write. An
// escape hatch or an extension can change each listener and each cluster of a
// proxy, which includes the intention filters.
func (s *NodeService) VetEnvoyOverride(authz acl.Authorizer, authzContext *acl.AuthorizerContext) error {
	assert.That(authz != nil, "the authorizer must not be nil")
	assert.That(authzContext != nil, "the authorizer context must not be nil")
	if !s.HasEnvoyOverride() {
		return nil
	}
	return authz.ToAllowAuthorizer().MeshWriteAllowed(authzContext)
}
