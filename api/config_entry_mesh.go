// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
)

// MeshConfigEntry holds the global configuration of all the service mesh
// proxies.
type MeshConfigEntry struct {
	// Partition is the partition of the MeshConfigEntry. Only Consul
	// Enterprise has partitions.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the MeshConfigEntry. Only Consul
	// Enterprise has namespaces.
	Namespace string `json:",omitempty"`

	// TransparentProxy applies configuration specific to proxies
	// in transparent mode.
	TransparentProxy TransparentProxyMeshConfig `alias:"transparent_proxy"`

	// AllowEnablingPermissiveMutualTLS must be true before you can set
	// MutualTLSMode=permissive in service-defaults or proxy-defaults.
	AllowEnablingPermissiveMutualTLS bool `json:",omitempty" alias:"allow_enabling_permissive_mutual_tls"`

	// TLS holds the TLS settings of the mesh.
	TLS *MeshTLSConfig `json:",omitempty"`

	// HTTP holds the HTTP settings of the mesh.
	HTTP *MeshHTTPConfig `json:",omitempty"`

	// Peering holds the peering settings of the mesh.
	Peering *PeeringMeshConfig `json:",omitempty"`

	// Meta is the metadata of the config entry.
	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. Only
	// the server sets this field.
	CreateIndex uint64

	// ModifyIndex is the index for the check-and-set operations. You can also
	// put it in the WaitIndex of the QueryOptions to make a query that waits
	// for a change.
	ModifyIndex uint64
}

// TransparentProxyMeshConfig holds the mesh settings of the proxies in
// transparent mode.
type TransparentProxyMeshConfig struct {
	MeshDestinationsOnly bool `alias:"mesh_destinations_only"`
}

// MeshTLSConfig holds the TLS settings of the inbound and outbound traffic of
// the mesh.
type MeshTLSConfig struct {
	Incoming *MeshDirectionalTLSConfig `json:",omitempty"`
	Outgoing *MeshDirectionalTLSConfig `json:",omitempty"`
}

// MeshDirectionalTLSConfig holds the TLS settings of one traffic direction.
type MeshDirectionalTLSConfig struct {
	TLSMinVersion string   `json:",omitempty" alias:"tls_min_version"`
	TLSMaxVersion string   `json:",omitempty" alias:"tls_max_version"`
	CipherSuites  []string `json:",omitempty" alias:"cipher_suites"`
}

// MeshHTTPConfig holds the HTTP settings of the mesh.
type MeshHTTPConfig struct {
	SanitizeXForwardedClientCert bool `alias:"sanitize_x_forwarded_client_cert"`

	// `Incoming` holds the settings of the inbound HTTP traffic of each mesh
	// proxy.
	Incoming *MeshDirectionalHTTPConfig `json:",omitempty"`
}

// MeshDirectionalHTTPConfig holds the HTTP settings of one traffic direction.
type MeshDirectionalHTTPConfig struct {
	RequestNormalization *RequestNormalizationMeshConfig `json:",omitempty" alias:"request_normalization"`
}

// RequestNormalizationMeshConfig sets how a mesh proxy changes the path and
// the headers of an inbound request before it applies the L7 intentions. The
// zero value is the safe value. The proxy normalizes the path and merges
// repeated slashes. It redirects a path with an escaped slash to the path
// without the escape.
type RequestNormalizationMeshConfig struct {
	InsecureDisablePathNormalization bool   `json:",omitempty" alias:"insecure_disable_path_normalization"`
	InsecureKeepRepeatedSlashes      bool   `json:",omitempty" alias:"insecure_keep_repeated_slashes"`
	PathWithEscapedSlashesAction     string `json:",omitempty" alias:"path_with_escaped_slashes_action"`
	HeadersWithUnderscoresAction     string `json:",omitempty" alias:"headers_with_underscores_action"`
}

// PeeringMeshConfig holds the peering settings of the mesh.
type PeeringMeshConfig struct {
	PeerThroughMeshGateways bool `json:",omitempty" alias:"peer_through_mesh_gateways"`
}

// GetKind implements ConfigEntry.
func (e *MeshConfigEntry) GetKind() string { return MeshConfig }

// GetName implements ConfigEntry.
func (e *MeshConfigEntry) GetName() string { return MeshConfigMesh }

// GetPartition implements ConfigEntry.
func (e *MeshConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *MeshConfigEntry) GetNamespace() string { return e.Namespace }

// GetMeta implements ConfigEntry.
func (e *MeshConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *MeshConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *MeshConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// MarshalJSON adds the Kind field, so that a decoder can decode the JSON into
// the correct type.
func (e *MeshConfigEntry) MarshalJSON() ([]byte, error) {
	type Alias MeshConfigEntry
	source := &struct {
		Kind string
		*Alias
	}{
		Kind:  MeshConfig,
		Alias: (*Alias)(e),
	}
	return json.Marshal(source)
}
