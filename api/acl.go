// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package api is the Go client of the HTTP API of the agent.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/go-viper/mapstructure/v2"
)

const (
	// ACLClientType is the client type of a legacy token.
	ACLClientType = "client"

	// ACLManagementType is the management type of a legacy token.
	ACLManagementType = "management"
)

// ACLLink is a link to a policy or a role, by ID or by name.
type ACLLink struct {
	ID   string
	Name string
}

type (
	// ACLTokenPolicyLink is a link from a token to a policy.
	ACLTokenPolicyLink = ACLLink
	// ACLTokenRoleLink is a link from a token to a role.
	ACLTokenRoleLink = ACLLink
)

// ACLToken is an ACL token.
type ACLToken struct {
	CreateIndex       uint64
	ModifyIndex       uint64
	AccessorID        string
	SecretID          string
	Description       string
	Policies          []*ACLTokenPolicyLink `json:",omitempty"`
	Roles             []*ACLTokenRoleLink   `json:",omitempty"`
	ServiceIdentities []*ACLServiceIdentity `json:",omitempty"`
	NodeIdentities    []*ACLNodeIdentity    `json:",omitempty"`
	TemplatedPolicies []*ACLTemplatedPolicy `json:",omitempty"`
	Local             bool
	AuthMethod        string        `json:",omitempty"`
	ExpirationTTL     time.Duration `json:",omitempty"`
	ExpirationTime    *time.Time    `json:",omitempty"`
	CreateTime        time.Time     `json:",omitempty"`
	Hash              []byte        `json:",omitempty"`

	// Rules is a field of the legacy tokens. Consul 1.4 deprecated the
	// legacy tokens (ACL-Legacy-Compat).
	Rules string `json:"-"`

	// Namespace is the namespace of the token. Only Consul Enterprise uses
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the token. Only Consul Enterprise uses
	// partitions.
	Partition string `json:",omitempty"`

	// AuthMethodNamespace is the namespace of the auth method of the token.
	// Only Consul Enterprise uses namespaces.
	AuthMethodNamespace string `json:",omitempty"`
}

// ACLTokenExpanded is a token with the contents of its policies and roles,
// and the data that the agent used to resolve it.
type ACLTokenExpanded struct {
	ExpandedPolicies []ACLPolicy
	ExpandedRoles    []ACLRole

	NamespaceDefaultPolicyIDs []string
	NamespaceDefaultRoleIDs   []string

	AgentACLDefaultPolicy string
	AgentACLDownPolicy    string
	ResolvedByAgent       string

	ACLToken
}

// ACLTokenListEntry is a token in a token list.
type ACLTokenListEntry struct {
	CreateIndex       uint64
	ModifyIndex       uint64
	AccessorID        string
	SecretID          string
	Description       string
	Policies          []*ACLTokenPolicyLink `json:",omitempty"`
	Roles             []*ACLTokenRoleLink   `json:",omitempty"`
	ServiceIdentities []*ACLServiceIdentity `json:",omitempty"`
	NodeIdentities    []*ACLNodeIdentity    `json:",omitempty"`
	TemplatedPolicies []*ACLTemplatedPolicy `json:",omitempty"`
	Local             bool
	AuthMethod        string     `json:",omitempty"`
	ExpirationTime    *time.Time `json:",omitempty"`
	CreateTime        time.Time
	Hash              []byte
	Legacy            bool `json:"-"` // Deprecated: Consul 1.4 deprecated the legacy tokens.

	// Namespace is the namespace of the token. Only Consul Enterprise uses
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the token. Only Consul Enterprise uses
	// partitions.
	Partition string `json:",omitempty"`

	// AuthMethodNamespace is the namespace of the auth method of the token.
	// Only Consul Enterprise uses namespaces.
	AuthMethodNamespace string `json:",omitempty"`
}

// ACLEntry is a legacy ACL token. Consul 1.4 deprecated the legacy tokens.
type ACLEntry struct {
	CreateIndex uint64
	ModifyIndex uint64
	ID          string
	Name        string
	Type        string
	Rules       string
}

// ACLReplicationStatus is the status of the ACL replication.
type ACLReplicationStatus struct {
	Enabled              bool
	Running              bool
	SourceDatacenter     string
	ReplicationType      string
	ReplicatedIndex      uint64
	ReplicatedRoleIndex  uint64
	ReplicatedTokenIndex uint64
	LastSuccess          time.Time
	LastError            time.Time
	LastErrorMessage     string
}

// ACLServiceIdentity gives all the permissions that a service needs to use
// the identity of the named service in the catalog and in Connect.
type ACLServiceIdentity struct {
	ServiceName string
	Datacenters []string `json:",omitempty"`
}

// ACLNodeIdentity gives all the permissions that a node needs to use the
// identity of the named node in the catalog and in Connect.
type ACLNodeIdentity struct {
	NodeName   string
	Datacenter string
}

// ACLPolicy is an ACL policy.
type ACLPolicy struct {
	ID          string
	Name        string
	Description string
	Rules       string
	Datacenters []string
	Hash        []byte
	CreateIndex uint64
	ModifyIndex uint64

	// Namespace is the namespace of the policy. Only Consul Enterprise uses
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the policy. Only Consul Enterprise uses
	// partitions.
	Partition string `json:",omitempty"`
}

// ACLPolicyListEntry is a policy in a policy list. It has no rules.
type ACLPolicyListEntry struct {
	ID          string
	Name        string
	Description string
	Datacenters []string
	Hash        []byte
	CreateIndex uint64
	ModifyIndex uint64

	// Namespace is the namespace of the policy. Only Consul Enterprise uses
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the policy. Only Consul Enterprise uses
	// partitions.
	Partition string `json:",omitempty"`
}

// ACLRolePolicyLink is a link from a role to a policy.
type ACLRolePolicyLink = ACLLink

// ACLRole is an ACL role.
type ACLRole struct {
	ID                string
	Name              string
	Description       string
	Policies          []*ACLRolePolicyLink  `json:",omitempty"`
	ServiceIdentities []*ACLServiceIdentity `json:",omitempty"`
	NodeIdentities    []*ACLNodeIdentity    `json:",omitempty"`
	TemplatedPolicies []*ACLTemplatedPolicy `json:",omitempty"`
	Hash              []byte
	CreateIndex       uint64
	ModifyIndex       uint64

	// Namespace is the namespace of the role. Only Consul Enterprise uses
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the role. Only Consul Enterprise uses
	// partitions.
	Partition string `json:",omitempty"`
}

// BindingRuleBindType is the type of the identity that a binding rule gives.
type BindingRuleBindType string

const (
	// BindingRuleBindTypeService gives a service identity with the bind
	// name.
	BindingRuleBindTypeService BindingRuleBindType = "service"

	// BindingRuleBindTypeRole gives the roles that have the bind name. The
	// roles must exist.
	BindingRuleBindTypeRole BindingRuleBindType = "role"

	// BindingRuleBindTypeTemplatedPolicy gives the templated policy that has
	// the bind name. The bind variables are the variables of the template.
	BindingRuleBindTypeTemplatedPolicy BindingRuleBindType = "templated-policy"
)

// ACLBindingRule is a binding rule. It gives identities to the tokens that
// an auth method makes.
type ACLBindingRule struct {
	ID          string
	Description string
	AuthMethod  string
	Selector    string
	BindType    BindingRuleBindType
	BindName    string

	// BindVars has the variables for BindingRuleBindTypeTemplatedPolicy. A
	// value can contain ${var} for a variable of the identity.
	BindVars *ACLTemplatedPolicyVariables `json:",omitempty"`

	CreateIndex uint64
	ModifyIndex uint64

	// Namespace is the namespace of the binding rule. Only Consul Enterprise
	// uses namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the binding rule. Only Consul Enterprise
	// uses partitions.
	Partition string `json:",omitempty"`
}

// ACLAuthMethod is an auth method.
type ACLAuthMethod struct {
	Name        string
	Type        string
	DisplayName string        `json:",omitempty"`
	Description string        `json:",omitempty"`
	MaxTokenTTL time.Duration `json:",omitempty"`

	// TokenLocality is the kind of the tokens that the auth method makes:
	// "local" or "global". The default is "local".
	TokenLocality string `json:",omitempty"`

	// Config is the configuration of the auth method. It must contain only
	// simple values, lists and maps.
	Config map[string]interface{}

	CreateIndex uint64
	ModifyIndex uint64

	// NamespaceRules apply only to auth methods in the default namespace.
	// Only Consul Enterprise uses namespaces.
	NamespaceRules []*ACLAuthMethodNamespaceRule `json:",omitempty"`

	// Namespace is the namespace of the auth method. Only Consul Enterprise
	// uses namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the auth method. Only Consul Enterprise
	// uses partitions.
	Partition string `json:",omitempty"`
}

// ACLTokenFilterOptions are the filters of TokenListFiltered.
type ACLTokenFilterOptions struct {
	AuthMethod  string `json:",omitempty"`
	Policy      string `json:",omitempty"`
	Role        string `json:",omitempty"`
	ServiceName string `json:",omitempty"`
}

// durationJSON returns the JSON text of d. It returns an empty string for
// 0, so that omitempty removes the field.
func durationJSON(d time.Duration) string {
	if d == 0 {
		return ""
	}
	return d.String()
}

// parseDurationJSON sets d from the JSON text s. It does not change d if s
// is empty.
func parseDurationJSON(s string, d *time.Duration) error {
	if s == "" {
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MarshalJSON encodes MaxTokenTTL as a duration text.
func (m *ACLAuthMethod) MarshalJSON() ([]byte, error) {
	type Alias ACLAuthMethod
	exported := &struct {
		MaxTokenTTL string `json:",omitempty"`
		*Alias
	}{
		MaxTokenTTL: durationJSON(m.MaxTokenTTL),
		Alias:       (*Alias)(m),
	}
	return json.Marshal(exported)
}

// UnmarshalJSON decodes MaxTokenTTL from a duration text.
func (m *ACLAuthMethod) UnmarshalJSON(data []byte) error {
	type Alias ACLAuthMethod
	aux := &struct {
		MaxTokenTTL string
		*Alias
	}{
		Alias: (*Alias)(m),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	return parseDurationJSON(aux.MaxTokenTTL, &m.MaxTokenTTL)
}

// ACLAuthMethodNamespaceRule puts the tokens of an auth method in a
// namespace.
type ACLAuthMethodNamespaceRule struct {
	// Selector is an expression. It must match the verified identity
	// attributes that the auth method returns at login.
	Selector string `json:",omitempty"`

	// BindNamespace is the namespace of the binding. It can contain the
	// names of the available fields in the HIL ${foo} syntax.
	//
	// If it is empty, the namespace is the namespace of the auth method.
	BindNamespace string `json:",omitempty"`
}

// ACLAuthMethodListEntry is an auth method in an auth method list.
type ACLAuthMethodListEntry struct {
	Name        string
	Type        string
	DisplayName string        `json:",omitempty"`
	Description string        `json:",omitempty"`
	MaxTokenTTL time.Duration `json:",omitempty"`

	// TokenLocality is the kind of the tokens that the auth method makes:
	// "local" or "global". The default is "local".
	TokenLocality string `json:",omitempty"`
	CreateIndex   uint64
	ModifyIndex   uint64

	// Namespace is the namespace of the auth method. Only Consul Enterprise
	// uses namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the auth method. Only Consul Enterprise
	// uses partitions.
	Partition string `json:",omitempty"`
}

// MarshalJSON encodes MaxTokenTTL as a duration text, as ACLAuthMethod
// does.
func (m *ACLAuthMethodListEntry) MarshalJSON() ([]byte, error) {
	type Alias ACLAuthMethodListEntry
	exported := &struct {
		MaxTokenTTL string `json:",omitempty"`
		*Alias
	}{
		MaxTokenTTL: durationJSON(m.MaxTokenTTL),
		Alias:       (*Alias)(m),
	}
	return json.Marshal(exported)
}

// UnmarshalJSON decodes MaxTokenTTL from a duration text, as ACLAuthMethod
// does.
func (m *ACLAuthMethodListEntry) UnmarshalJSON(data []byte) error {
	type Alias ACLAuthMethodListEntry
	aux := &struct {
		MaxTokenTTL string
		*Alias
	}{
		Alias: (*Alias)(m),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	return parseDurationJSON(aux.MaxTokenTTL, &m.MaxTokenTTL)
}

// ParseKubernetesAuthMethodConfig decodes the configuration map raw of a
// Kubernetes auth method.
func ParseKubernetesAuthMethodConfig(raw map[string]interface{}) (*KubernetesAuthMethodConfig, error) {
	var config KubernetesAuthMethodConfig
	decodeConf := &mapstructure.DecoderConfig{
		Result:           &config,
		WeaklyTypedInput: true,
	}

	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return nil, err
	}

	if err := decoder.Decode(raw); err != nil {
		return nil, fmt.Errorf("error decoding config: %w", err)
	}

	return &config, nil
}

// KubernetesAuthMethodConfig is the configuration of the built-in
// Kubernetes auth method.
type KubernetesAuthMethodConfig struct {
	Host              string `json:",omitempty"`
	CACert            string `json:",omitempty"`
	ServiceAccountJWT string `json:",omitempty"`
}

// RenderToConfig returns the configuration as a map for the
// ACLAuthMethod.Config field.
func (c *KubernetesAuthMethodConfig) RenderToConfig() map[string]interface{} {
	return map[string]interface{}{
		"Host":              c.Host,
		"CACert":            c.CACert,
		"ServiceAccountJWT": c.ServiceAccountJWT,
	}
}

// OIDCAuthMethodConfig is the configuration of the built-in OIDC and JWT
// auth methods.
type OIDCAuthMethodConfig struct {
	// The fields of the oidc type and the jwt type.
	JWTSupportedAlgs    []string          `json:",omitempty"`
	BoundAudiences      []string          `json:",omitempty"`
	ClaimMappings       map[string]string `json:",omitempty"`
	ListClaimMappings   map[string]string `json:",omitempty"`
	OIDCDiscoveryURL    string            `json:",omitempty"`
	OIDCDiscoveryCACert string            `json:",omitempty"`
	// The fields of the oidc type only.
	OIDCClientID        string   `json:",omitempty"`
	OIDCClientSecret    string   `json:",omitempty"`
	OIDCScopes          []string `json:",omitempty"`
	OIDCACRValues       []string `json:",omitempty"`
	AllowedRedirectURIs []string `json:",omitempty"`
	VerboseOIDCLogging  bool     `json:",omitempty"`
	// OIDCClientUsePKCE sends a PKCE challenge (RFC 7636). The default is true.
	OIDCClientUsePKCE *bool `json:",omitempty"`
	// The fields of the jwt type only.
	JWKSURL              string        `json:",omitempty"`
	JWKSCACert           string        `json:",omitempty"`
	JWTValidationPubKeys []string      `json:",omitempty"`
	BoundIssuer          string        `json:",omitempty"`
	ExpirationLeeway     time.Duration `json:",omitempty"`
	NotBeforeLeeway      time.Duration `json:",omitempty"`
	ClockSkewLeeway      time.Duration `json:",omitempty"`
}

// RenderToConfig returns the configuration as a map for the
// ACLAuthMethod.Config field.
func (c *OIDCAuthMethodConfig) RenderToConfig() map[string]interface{} {
	out := map[string]interface{}{
		// The fields of the oidc type and the jwt type.
		"JWTSupportedAlgs":    c.JWTSupportedAlgs,
		"BoundAudiences":      c.BoundAudiences,
		"ClaimMappings":       c.ClaimMappings,
		"ListClaimMappings":   c.ListClaimMappings,
		"OIDCDiscoveryURL":    c.OIDCDiscoveryURL,
		"OIDCDiscoveryCACert": c.OIDCDiscoveryCACert,
		// The fields of the oidc type only.
		"OIDCClientID":        c.OIDCClientID,
		"OIDCClientSecret":    c.OIDCClientSecret,
		"OIDCScopes":          c.OIDCScopes,
		"OIDCACRValues":       c.OIDCACRValues,
		"AllowedRedirectURIs": c.AllowedRedirectURIs,
		"VerboseOIDCLogging":  c.VerboseOIDCLogging,
		// The fields of the jwt type only.
		"JWKSURL":              c.JWKSURL,
		"JWKSCACert":           c.JWKSCACert,
		"JWTValidationPubKeys": c.JWTValidationPubKeys,
		"BoundIssuer":          c.BoundIssuer,
		"ExpirationLeeway":     c.ExpirationLeeway,
		"NotBeforeLeeway":      c.NotBeforeLeeway,
		"ClockSkewLeeway":      c.ClockSkewLeeway,
	}
	if c.OIDCClientUsePKCE != nil {
		out["OIDCClientUsePKCE"] = *c.OIDCClientUsePKCE
	}
	return out
}

// ACLLoginParams are the parameters of Login.
type ACLLoginParams struct {
	AuthMethod  string
	BearerToken string
	Meta        map[string]string `json:",omitempty"`
}

// ACLOIDCAuthURLParams are the parameters of OIDCAuthURL.
type ACLOIDCAuthURLParams struct {
	AuthMethod  string
	RedirectURI string
	ClientNonce string
	Meta        map[string]string `json:",omitempty"`
}

// ACL gives access to the ACL endpoints.
type ACL struct {
	c *Client
}

// ACL returns a handle to the ACL endpoints.
func (c *Client) ACL() *ACL {
	return &ACL{c}
}

// BootstrapRequest is the body of a bootstrap request that gives the
// bootstrap token.
type BootstrapRequest struct {
	BootstrapSecret string
}

// Bootstrap does the ACL bootstrap of a cluster one time. It returns the
// first management token.
func (a *ACL) Bootstrap() (*ACLToken, *WriteMeta, error) {
	return a.BootstrapWithToken("")
}

// BootstrapWithToken does the ACL bootstrap with the secret btoken. If
// btoken is empty, the server makes the secret.
func (a *ACL) BootstrapWithToken(btoken string) (*ACLToken, *WriteMeta, error) {
	var in interface{}
	if btoken != "" {
		in = &BootstrapRequest{BootstrapSecret: btoken}
	}
	return sendPointer[ACLToken](context.Background(), a.c, http.MethodPut, "/v1/acl/bootstrap", in, nil)
}

// legacyID is the response of the legacy create and clone endpoints.
type legacyID struct{ ID string }

// Create makes a legacy token.
//
// Deprecated: Use TokenCreate.
func (a *ACL) Create(acl *ACLEntry, q *WriteOptions) (string, *WriteMeta, error) {
	out, wm, err := sendPointer[legacyID](q.Context(), a.c, http.MethodPut, "/v1/acl/create", acl, q)
	if err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// Update changes the rules of a legacy token.
//
// Deprecated: Use TokenUpdate.
func (a *ACL) Update(acl *ACLEntry, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodPut, "/v1/acl/update", acl, nil, q)
}

// Destroy deletes the legacy token with the ID id.
//
// Deprecated: Use TokenDelete.
func (a *ACL) Destroy(id string, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodPut, "/v1/acl/destroy/"+id, nil, nil, q)
}

// Clone makes a copy of the legacy token with the ID id.
//
// Deprecated: Use TokenClone.
func (a *ACL) Clone(id string, q *WriteOptions) (string, *WriteMeta, error) {
	out, wm, err := sendPointer[legacyID](q.Context(), a.c, http.MethodPut, "/v1/acl/clone/"+id, nil, q)
	if err != nil {
		return "", nil, err
	}
	return out.ID, wm, nil
}

// Info returns the legacy token with the ID id, or nil.
//
// Deprecated: Use TokenRead.
func (a *ACL) Info(id string, q *QueryOptions) (*ACLEntry, *QueryMeta, error) {
	entries, qm, err := queryValue[[]*ACLEntry](q.Context(), a.c, "/v1/acl/info/"+id, nil, q)
	if err != nil {
		return nil, nil, err
	}
	if len(entries) > 0 {
		return entries[0], qm, nil
	}
	return nil, qm, nil
}

// List returns all the legacy tokens.
//
// Deprecated: Use TokenList.
func (a *ACL) List(q *QueryOptions) ([]*ACLEntry, *QueryMeta, error) {
	return queryValue[[]*ACLEntry](q.Context(), a.c, "/v1/acl/list", nil, q)
}

// Replication returns the status of the ACL replication in the datacenter.
func (a *ACL) Replication(q *QueryOptions) (*ACLReplicationStatus, *QueryMeta, error) {
	return queryValue[*ACLReplicationStatus](q.Context(), a.c, "/v1/acl/replication", nil, q)
}

// TokenCreate makes a token. If the AccessorID or the SecretID of token is
// empty, the server makes it.
func (a *ACL) TokenCreate(token *ACLToken, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPut, "/v1/acl/token", token, q)
}

// TokenUpdate changes a token. It does not change the AccessorID or the
// SecretID. The AccessorID of token must have a value. If the SecretID is
// empty, the server keeps the current value.
func (a *ACL) TokenUpdate(token *ACLToken, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	if token.AccessorID == "" {
		return nil, nil, errors.New("must specify an AccessorID for Token Updating")
	}
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPut, "/v1/acl/token/"+token.AccessorID, token, q)
}

// TokenClone makes a token with the policies and the locality of the token
// with the accessor ID accessorID. The new token has its own AccessorID and
// SecretID, and the description description.
func (a *ACL) TokenClone(accessorID, description string, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	if accessorID == "" {
		return nil, nil, errors.New("must specify a token AccessorID for Token Cloning")
	}
	in := struct{ Description string }{description}
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPut, "/v1/acl/token/"+accessorID+"/clone", in, q)
}

// TokenDelete deletes the token with the accessor ID accessorID.
func (a *ACL) TokenDelete(accessorID string, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodDelete, "/v1/acl/token/"+accessorID, nil, nil, q)
}

// TokenRead returns all the data of the token with the accessor ID
// accessorID.
func (a *ACL) TokenRead(accessorID string, q *QueryOptions) (*ACLToken, *QueryMeta, error) {
	return queryPointer[ACLToken](q.Context(), a.c, "/v1/acl/token/"+accessorID, nil, q)
}

// TokenReadExpanded returns all the data of the token with the accessor ID
// accessorID, and the contents of its policies and roles.
func (a *ACL) TokenReadExpanded(accessorID string, q *QueryOptions) (*ACLTokenExpanded, *QueryMeta, error) {
	params := map[string]string{"expanded": "true"}
	return queryPointer[ACLTokenExpanded](q.Context(), a.c, "/v1/acl/token/"+accessorID, params, q)
}

// TokenReadSelf returns all the data of the token of the client. Use it to
// read a token by its SecretID.
func (a *ACL) TokenReadSelf(q *QueryOptions) (*ACLToken, *QueryMeta, error) {
	return queryPointer[ACLToken](q.Context(), a.c, "/v1/acl/token/self", nil, q)
}

// TokenList returns all the tokens. The list has no SecretIDs. Use
// TokenRead to get a SecretID.
func (a *ACL) TokenList(q *QueryOptions) ([]*ACLTokenListEntry, *QueryMeta, error) {
	return queryValue[[]*ACLTokenListEntry](q.Context(), a.c, "/v1/acl/tokens", nil, q)
}

// TokenListFiltered returns the tokens that match the filters t. The list
// has no SecretIDs. Use TokenRead to get a SecretID.
func (a *ACL) TokenListFiltered(t ACLTokenFilterOptions, q *QueryOptions) ([]*ACLTokenListEntry, *QueryMeta, error) {
	params := make(map[string]string, 4)
	for name, value := range map[string]string{
		"authmethod":  t.AuthMethod,
		"policy":      t.Policy,
		"role":        t.Role,
		"servicename": t.ServiceName,
	} {
		if value != "" {
			params[name] = value
		}
	}
	return queryValue[[]*ACLTokenListEntry](q.Context(), a.c, "/v1/acl/tokens", params, q)
}

// PolicyCreate makes a policy. The ID of policy must be empty, because the
// server makes the ID.
func (a *ACL) PolicyCreate(policy *ACLPolicy, q *WriteOptions) (*ACLPolicy, *WriteMeta, error) {
	if policy.ID != "" {
		return nil, nil, errors.New("cannot specify an ID in Policy Creation")
	}
	return sendPointer[ACLPolicy](q.Context(), a.c, http.MethodPut, "/v1/acl/policy", policy, q)
}

// PolicyUpdate changes a policy. The ID of policy must be the ID of a
// policy that exists.
func (a *ACL) PolicyUpdate(policy *ACLPolicy, q *WriteOptions) (*ACLPolicy, *WriteMeta, error) {
	if policy.ID == "" {
		return nil, nil, errors.New("must specify an ID in Policy Update")
	}
	return sendPointer[ACLPolicy](q.Context(), a.c, http.MethodPut, "/v1/acl/policy/"+policy.ID, policy, q)
}

// PolicyDelete deletes the policy with the ID policyID.
func (a *ACL) PolicyDelete(policyID string, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodDelete, "/v1/acl/policy/"+policyID, nil, nil, q)
}

// PolicyRead returns the policy with the ID policyID, with its rules.
func (a *ACL) PolicyRead(policyID string, q *QueryOptions) (*ACLPolicy, *QueryMeta, error) {
	return queryPointer[ACLPolicy](q.Context(), a.c, "/v1/acl/policy/"+policyID, nil, q)
}

// PolicyReadByName returns the policy with the name policyName, with its
// rules. It returns nil if the policy does not exist.
func (a *ACL) PolicyReadByName(policyName string, q *QueryOptions) (*ACLPolicy, *QueryMeta, error) {
	return queryOptionalPointer[ACLPolicy](q.Context(), a.c, "/v1/acl/policy/name/"+url.QueryEscape(policyName), q)
}

// PolicyList returns all the policies. The list has no rules. Use
// PolicyRead to get the rules of a policy.
func (a *ACL) PolicyList(q *QueryOptions) ([]*ACLPolicyListEntry, *QueryMeta, error) {
	return queryValue[[]*ACLPolicyListEntry](q.Context(), a.c, "/v1/acl/policies", nil, q)
}

// RulesTranslate translated the legacy rule syntax into the current syntax.
//
// Deprecated: The server does not translate the legacy syntax. This
// function always returns an error.
func (a *ACL) RulesTranslate(_ io.Reader) (string, error) {
	return "", errors.New("legacy ACL rules were deprecated in Consul 1.4")
}

// RulesTranslateToken translated the rules of a legacy token into the
// current syntax.
//
// Deprecated: The server does not translate the legacy syntax. This
// function always returns an error.
func (a *ACL) RulesTranslateToken(_ string) (string, error) {
	return "", errors.New("legacy ACL tokens and rules were deprecated in Consul 1.4")
}

// RoleCreate makes a role. The ID of role must be empty, because the server
// makes the ID.
func (a *ACL) RoleCreate(role *ACLRole, q *WriteOptions) (*ACLRole, *WriteMeta, error) {
	if role.ID != "" {
		return nil, nil, errors.New("cannot specify an ID in Role Creation")
	}
	return sendPointer[ACLRole](q.Context(), a.c, http.MethodPut, "/v1/acl/role", role, q)
}

// RoleUpdate changes a role. The ID of role must be the ID of a role that
// exists.
func (a *ACL) RoleUpdate(role *ACLRole, q *WriteOptions) (*ACLRole, *WriteMeta, error) {
	if role.ID == "" {
		return nil, nil, errors.New("must specify an ID in Role Update")
	}
	return sendPointer[ACLRole](q.Context(), a.c, http.MethodPut, "/v1/acl/role/"+role.ID, role, q)
}

// RoleDelete deletes the role with the ID roleID.
func (a *ACL) RoleDelete(roleID string, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodDelete, "/v1/acl/role/"+roleID, nil, nil, q)
}

// RoleRead returns the role with the ID roleID. It returns nil if the role
// does not exist.
func (a *ACL) RoleRead(roleID string, q *QueryOptions) (*ACLRole, *QueryMeta, error) {
	return queryOptionalPointer[ACLRole](q.Context(), a.c, "/v1/acl/role/"+roleID, q)
}

// RoleReadByName returns the role with the name roleName. It returns nil if
// the role does not exist.
func (a *ACL) RoleReadByName(roleName string, q *QueryOptions) (*ACLRole, *QueryMeta, error) {
	return queryOptionalPointer[ACLRole](q.Context(), a.c, "/v1/acl/role/name/"+url.QueryEscape(roleName), q)
}

// RoleList returns all the roles. The list does not have all the data of a
// role. Use RoleRead to get all the data.
func (a *ACL) RoleList(q *QueryOptions) ([]*ACLRole, *QueryMeta, error) {
	return queryValue[[]*ACLRole](q.Context(), a.c, "/v1/acl/roles", nil, q)
}

// AuthMethodCreate makes an auth method.
func (a *ACL) AuthMethodCreate(method *ACLAuthMethod, q *WriteOptions) (*ACLAuthMethod, *WriteMeta, error) {
	if method.Name == "" {
		return nil, nil, errors.New("must specify a Name in Auth Method Creation")
	}
	return sendPointer[ACLAuthMethod](q.Context(), a.c, http.MethodPut, "/v1/acl/auth-method", method, q)
}

// AuthMethodUpdate changes an auth method.
func (a *ACL) AuthMethodUpdate(method *ACLAuthMethod, q *WriteOptions) (*ACLAuthMethod, *WriteMeta, error) {
	if method.Name == "" {
		return nil, nil, errors.New("must specify a Name in Auth Method Update")
	}
	return sendPointer[ACLAuthMethod](q.Context(), a.c, http.MethodPut, "/v1/acl/auth-method/"+url.QueryEscape(method.Name), method, q)
}

// AuthMethodDelete deletes the auth method with the name methodName.
func (a *ACL) AuthMethodDelete(methodName string, q *WriteOptions) (*WriteMeta, error) {
	if methodName == "" {
		return nil, errors.New("must specify a Name in Auth Method Delete")
	}
	return a.c.send(q.Context(), http.MethodDelete, "/v1/acl/auth-method/"+url.QueryEscape(methodName), nil, nil, q)
}

// AuthMethodRead returns the auth method with the name methodName. It
// returns nil if the auth method does not exist.
func (a *ACL) AuthMethodRead(methodName string, q *QueryOptions) (*ACLAuthMethod, *QueryMeta, error) {
	if methodName == "" {
		return nil, nil, errors.New("must specify a Name in Auth Method Read")
	}
	return queryOptionalPointer[ACLAuthMethod](q.Context(), a.c, "/v1/acl/auth-method/"+url.QueryEscape(methodName), q)
}

// AuthMethodList returns all the auth methods. The list does not have all
// the data of an auth method. Use AuthMethodRead to get all the data.
func (a *ACL) AuthMethodList(q *QueryOptions) ([]*ACLAuthMethodListEntry, *QueryMeta, error) {
	return queryValue[[]*ACLAuthMethodListEntry](q.Context(), a.c, "/v1/acl/auth-methods", nil, q)
}

// BindingRuleCreate makes a binding rule. The ID of rule must be empty,
// because the server makes the ID.
func (a *ACL) BindingRuleCreate(rule *ACLBindingRule, q *WriteOptions) (*ACLBindingRule, *WriteMeta, error) {
	if rule.ID != "" {
		return nil, nil, errors.New("cannot specify an ID in Binding Rule Creation")
	}
	return sendPointer[ACLBindingRule](q.Context(), a.c, http.MethodPut, "/v1/acl/binding-rule", rule, q)
}

// BindingRuleUpdate changes a binding rule. The ID of rule must be the ID of
// a binding rule that exists.
func (a *ACL) BindingRuleUpdate(rule *ACLBindingRule, q *WriteOptions) (*ACLBindingRule, *WriteMeta, error) {
	if rule.ID == "" {
		return nil, nil, errors.New("must specify an ID in Binding Rule Update")
	}
	return sendPointer[ACLBindingRule](q.Context(), a.c, http.MethodPut, "/v1/acl/binding-rule/"+rule.ID, rule, q)
}

// BindingRuleDelete deletes the binding rule with the ID bindingRuleID.
func (a *ACL) BindingRuleDelete(bindingRuleID string, q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodDelete, "/v1/acl/binding-rule/"+bindingRuleID, nil, nil, q)
}

// BindingRuleRead returns the binding rule with the ID bindingRuleID. It
// returns nil if the binding rule does not exist.
func (a *ACL) BindingRuleRead(bindingRuleID string, q *QueryOptions) (*ACLBindingRule, *QueryMeta, error) {
	return queryOptionalPointer[ACLBindingRule](q.Context(), a.c, "/v1/acl/binding-rule/"+bindingRuleID, q)
}

// BindingRuleList returns the binding rules of the auth method methodName.
// If methodName is empty, it returns all the binding rules.
func (a *ACL) BindingRuleList(methodName string, q *QueryOptions) ([]*ACLBindingRule, *QueryMeta, error) {
	var params map[string]string
	if methodName != "" {
		params = map[string]string{"authmethod": methodName}
	}
	return queryValue[[]*ACLBindingRule](q.Context(), a.c, "/v1/acl/binding-rules", params, q)
}

// Login gives the credentials of an auth method to the server, and returns
// a new token.
func (a *ACL) Login(auth *ACLLoginParams, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPost, "/v1/acl/login", auth, q)
}

// Logout deletes the token that Login made.
func (a *ACL) Logout(q *WriteOptions) (*WriteMeta, error) {
	return a.c.send(q.Context(), http.MethodPost, "/v1/acl/logout", nil, nil, q)
}

// Refresh gives the login token of q a new expiration time. The auth method
// must check the bearer token of auth again, and its binding rules must give
// the same grants as the token has. The token keeps its secret. ExpirationTTL
// of the reply is the time from the refresh to the new expiration time.
func (a *ACL) Refresh(auth *ACLLoginParams, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPost, "/v1/acl/refresh", auth, q)
}

// OIDCAuthURL returns an authorization URL that starts an OIDC login.
func (a *ACL) OIDCAuthURL(auth *ACLOIDCAuthURLParams, q *WriteOptions) (string, *WriteMeta, error) {
	if auth.AuthMethod == "" {
		return "", nil, errors.New("must specify an auth method name")
	}
	out, wm, err := sendPointer[aclOIDCAuthURLResponse](q.Context(), a.c, http.MethodPost, "/v1/acl/oidc/auth-url", auth, q)
	if err != nil {
		return "", nil, err
	}
	return out.AuthURL, wm, nil
}

// aclOIDCAuthURLResponse is the response of the OIDC authorization URL
// endpoint.
type aclOIDCAuthURLResponse struct {
	AuthURL string
}

// ACLOIDCCallbackParams are the parameters of OIDCCallback.
type ACLOIDCCallbackParams struct {
	AuthMethod  string
	State       string
	Code        string
	ClientNonce string
}

// OIDCCallback completes an OIDC login and returns a new token.
func (a *ACL) OIDCCallback(auth *ACLOIDCCallbackParams, q *WriteOptions) (*ACLToken, *WriteMeta, error) {
	if auth.AuthMethod == "" {
		return nil, nil, errors.New("must specify an auth method name")
	}
	return sendPointer[ACLToken](q.Context(), a.c, http.MethodPost, "/v1/acl/oidc/callback", auth, q)
}
