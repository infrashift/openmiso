// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// incomingRequestNormalization returns the request normalization of the
// inbound HTTP traffic from the mesh config entry. Without a setting, it
// returns the zero value, which is the safe value.
func incomingRequestNormalization(cfgSnap *proxycfg.ConfigSnapshot) *structs.RequestNormalizationMeshConfig {
	assert.That(cfgSnap != nil, "the config snapshot must not be nil")
	mesh := cfgSnap.MeshConfig()
	if mesh == nil || mesh.HTTP == nil || mesh.HTTP.Incoming == nil || mesh.HTTP.Incoming.RequestNormalization == nil {
		return &structs.RequestNormalizationMeshConfig{}
	}
	return mesh.HTTP.Incoming.RequestNormalization
}

// applyRequestNormalization sets the request normalization of an inbound HTTP
// connection manager. The RBAC filter of the L7 intentions then compares the
// normalized path (CVE-2024-10005).
func applyRequestNormalization(hcm *envoy_http_v3.HttpConnectionManager, rn *structs.RequestNormalizationMeshConfig) {
	assert.That(hcm != nil, "the HTTP connection manager must not be nil")
	assert.That(rn != nil, "the request normalization must not be nil")

	hcm.NormalizePath = makeBoolValue(!rn.InsecureDisablePathNormalization)
	hcm.MergeSlashes = !rn.InsecureKeepRepeatedSlashes
	hcm.PathWithEscapedSlashesAction = escapedSlashesAction(rn.PathWithEscapedSlashesAction)

	underscores := underscoresAction(rn.HeadersWithUnderscoresAction)
	if underscores == envoy_core_v3.HttpProtocolOptions_ALLOW {
		// ALLOW is the Envoy default. Do not add the options for it.
		return
	}
	if hcm.CommonHttpProtocolOptions == nil {
		hcm.CommonHttpProtocolOptions = &envoy_core_v3.HttpProtocolOptions{}
	}
	hcm.CommonHttpProtocolOptions.HeadersWithUnderscoresAction = underscores
}

// escapedSlashesAction returns the Envoy action for a path with an escaped
// slash. An empty or unknown value gives UNESCAPE_AND_REDIRECT.
func escapedSlashesAction(value string) envoy_http_v3.HttpConnectionManager_PathWithEscapedSlashesAction {
	switch value {
	case structs.PathWithEscapedSlashesKeepUnchanged:
		return envoy_http_v3.HttpConnectionManager_KEEP_UNCHANGED
	case structs.PathWithEscapedSlashesRejectRequest:
		return envoy_http_v3.HttpConnectionManager_REJECT_REQUEST
	case structs.PathWithEscapedSlashesUnescapeAndForward:
		return envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_FORWARD
	default:
		return envoy_http_v3.HttpConnectionManager_UNESCAPE_AND_REDIRECT
	}
}

// underscoresAction returns the Envoy action for a header name with an
// underscore. An empty or unknown value gives ALLOW.
func underscoresAction(value string) envoy_core_v3.HttpProtocolOptions_HeadersWithUnderscoresAction {
	switch value {
	case structs.HeadersWithUnderscoresRejectRequest:
		return envoy_core_v3.HttpProtocolOptions_REJECT_REQUEST
	case structs.HeadersWithUnderscoresDropHeader:
		return envoy_core_v3.HttpProtocolOptions_DROP_HEADER
	default:
		return envoy_core_v3.HttpProtocolOptions_ALLOW
	}
}
