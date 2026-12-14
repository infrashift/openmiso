// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import "time"

// ServiceIntentionsConfigEntry is the config entry that holds the intentions
// of one destination service.
type ServiceIntentionsConfigEntry struct {
	Kind      string
	Name      string
	Partition string `json:",omitempty"`
	Namespace string `json:",omitempty"`

	Sources []*SourceIntention
	JWT     *IntentionJWTRequirement `json:",omitempty"`

	Meta map[string]string `json:",omitempty"`

	CreateIndex uint64
	ModifyIndex uint64
}

// SourceIntention is one intention of a source service to the destination
// service of a ServiceIntentionsConfigEntry.
type SourceIntention struct {
	Name          string
	Peer          string                 `json:",omitempty"`
	Partition     string                 `json:",omitempty"`
	Namespace     string                 `json:",omitempty"`
	SamenessGroup string                 `json:",omitempty" alias:"sameness_group"`
	Action        IntentionAction        `json:",omitempty"`
	Permissions   []*IntentionPermission `json:",omitempty"`
	Precedence    int
	Type          IntentionSourceType
	Description   string `json:",omitempty"`

	LegacyID         string            `json:",omitempty" alias:"legacy_id"`
	LegacyMeta       map[string]string `json:",omitempty" alias:"legacy_meta"`
	LegacyCreateTime *time.Time        `json:",omitempty" alias:"legacy_create_time"`
	LegacyUpdateTime *time.Time        `json:",omitempty" alias:"legacy_update_time"`
}

// GetKind implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetKind() string { return e.Kind }

// GetName implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetName() string { return e.Name }

// GetPartition implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetNamespace() string { return e.Namespace }

// GetMeta implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *ServiceIntentionsConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// IntentionPermission is an L7 permission of a source intention. It gives the
// action for the requests that match the HTTP and JWT conditions.
type IntentionPermission struct {
	Action IntentionAction
	HTTP   *IntentionHTTPPermission `json:",omitempty"`
	JWT    *IntentionJWTRequirement `json:",omitempty"`
}

// IntentionHTTPPermission is the set of HTTP conditions that a request must
// match.
type IntentionHTTPPermission struct {
	PathExact  string `json:",omitempty" alias:"path_exact"`
	PathPrefix string `json:",omitempty" alias:"path_prefix"`
	PathRegex  string `json:",omitempty" alias:"path_regex"`

	Header []IntentionHTTPHeaderPermission `json:",omitempty"`

	Methods []string `json:",omitempty"`
}

// IntentionHTTPHeaderPermission is a condition on one HTTP header of a
// request.
type IntentionHTTPHeaderPermission struct {
	Name    string
	Present bool   `json:",omitempty"`
	Exact   string `json:",omitempty"`
	Prefix  string `json:",omitempty"`
	Suffix  string `json:",omitempty"`
	Regex   string `json:",omitempty"`
	Invert  bool   `json:",omitempty"`

	// Contains matches a header value that has this text. Envoy joins the
	// values of a repeated header with ",", so Exact does not match each
	// value of a repeated header (CVE-2024-10006).
	Contains string `json:",omitempty"`

	// IgnoreCase makes Exact, Prefix, Suffix and Contains compare the value
	// without the letter case.
	IgnoreCase bool `json:",omitempty" alias:"ignore_case"`
}

// IntentionJWTRequirement is the set of JWT providers that verify the JWT of
// a request.
type IntentionJWTRequirement struct {
	// Providers is a list of the providers that the proxy uses to verify a JWT.
	Providers []*IntentionJWTProvider `json:",omitempty"`
}

// IntentionJWTProvider is a JWT provider of an intention and the claims that
// the proxy verifies.
type IntentionJWTProvider struct {
	// Name is the name of the JWT provider. A "jwt-provider" config entry with
	// this name MUST exist.
	Name string `json:",omitempty"`

	// VerifyClaims is a list of additional claims to verify in a JWT's payload.
	VerifyClaims []*IntentionJWTClaimVerification `json:",omitempty" alias:"verify_claims"`
}

// IntentionJWTClaimVerification is one claim that the proxy verifies in the
// payload of a JWT.
type IntentionJWTClaimVerification struct {
	// Path is the path to the claim in the token JSON.
	Path []string `json:",omitempty"`

	// Value is the expected value at the given path:
	// - If the type at the path is a list then we verify
	//   that this value is contained in the list.
	//
	// - If the type at the path is a string then we verify
	//   that this value matches.
	Value string `json:",omitempty"`
}
