// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
)

// MeshDirectionalHTTPConfig holds the HTTP settings of one traffic direction.
type MeshDirectionalHTTPConfig struct {
	// RequestNormalization sets how a mesh proxy changes the path and the
	// headers of a request before it applies the L7 intentions.
	RequestNormalization *RequestNormalizationMeshConfig `json:",omitempty" alias:"request_normalization"`
}

// Values of RequestNormalizationMeshConfig.PathWithEscapedSlashesAction. An
// empty value means PathWithEscapedSlashesUnescapeAndRedirect.
const (
	PathWithEscapedSlashesKeepUnchanged       = "KEEP_UNCHANGED"
	PathWithEscapedSlashesRejectRequest       = "REJECT_REQUEST"
	PathWithEscapedSlashesUnescapeAndRedirect = "UNESCAPE_AND_REDIRECT"
	PathWithEscapedSlashesUnescapeAndForward  = "UNESCAPE_AND_FORWARD"
)

// Values of RequestNormalizationMeshConfig.HeadersWithUnderscoresAction. An
// empty value means HeadersWithUnderscoresAllow.
const (
	HeadersWithUnderscoresAllow         = "ALLOW"
	HeadersWithUnderscoresRejectRequest = "REJECT_REQUEST"
	HeadersWithUnderscoresDropHeader    = "DROP_HEADER"
)

// RequestNormalizationMeshConfig sets the request normalization of the
// inbound HTTP traffic of each mesh proxy (CVE-2024-10005). The L7
// intentions compare the path after the normalization. The zero value is the
// safe value.
type RequestNormalizationMeshConfig struct {
	// InsecureDisablePathNormalization stops the normalization of "." and ".."
	// path segments (RFC 3986). Then "/public/../admin" does not match an
	// intention for "/admin".
	InsecureDisablePathNormalization bool `json:",omitempty" alias:"insecure_disable_path_normalization"`

	// InsecureKeepRepeatedSlashes stops the merge of repeated slashes. Then
	// "//admin" does not match an intention for "/admin".
	InsecureKeepRepeatedSlashes bool `json:",omitempty" alias:"insecure_keep_repeated_slashes"`

	// PathWithEscapedSlashesAction sets what the proxy does with a path that
	// has an escaped slash ("%2F" or "%5C").
	PathWithEscapedSlashesAction string `json:",omitempty" alias:"path_with_escaped_slashes_action"`

	// HeadersWithUnderscoresAction sets what the proxy does with a header
	// whose name has an underscore.
	HeadersWithUnderscoresAction string `json:",omitempty" alias:"headers_with_underscores_action"`
}

// validateMeshHTTPConfig checks the HTTP settings of the mesh config entry.
func validateMeshHTTPConfig(cfg *MeshHTTPConfig) error {
	if cfg == nil || cfg.Incoming == nil || cfg.Incoming.RequestNormalization == nil {
		return nil
	}
	rn := cfg.Incoming.RequestNormalization
	switch rn.PathWithEscapedSlashesAction {
	case "", PathWithEscapedSlashesKeepUnchanged, PathWithEscapedSlashesRejectRequest,
		PathWithEscapedSlashesUnescapeAndRedirect, PathWithEscapedSlashesUnescapeAndForward:
	default:
		return fmt.Errorf("http.incoming.request_normalization.path_with_escaped_slashes_action: %q is not a known value", rn.PathWithEscapedSlashesAction)
	}
	switch rn.HeadersWithUnderscoresAction {
	case "", HeadersWithUnderscoresAllow, HeadersWithUnderscoresRejectRequest, HeadersWithUnderscoresDropHeader:
	default:
		return fmt.Errorf("http.incoming.request_normalization.headers_with_underscores_action: %q is not a known value", rn.HeadersWithUnderscoresAction)
	}
	return nil
}
