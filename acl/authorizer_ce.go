// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// AuthorizerContext holds more data for an authorizer to make a decision.
type AuthorizerContext struct {
	// Peer is the name of the peer that exports the resource.
	Peer string

	// Namespace is the namespace of the resource. An empty value is the
	// namespace default (ADR-0024).
	Namespace string
}

// NamespaceOrEmpty gives the normal form of the namespace, or "" for the
// namespace default. A nil c gives "".
func (c *AuthorizerContext) NamespaceOrEmpty() string {
	if c == nil {
		return ""
	}
	return NormalizeNamespace(c.Namespace)
}

// PeerOrEmpty gives the peer name, or "" when c is nil.
func (c *AuthorizerContext) PeerOrEmpty() string {
	if c == nil {
		return ""
	}
	return c.Peer
}

// enterpriseAuthorizer stub interface
type enterpriseAuthorizer interface{}

func enforceEnterprise(_ Authorizer, _ Resource, _, _ string, _ *AuthorizerContext) (bool, EnforcementDecision, error) {
	return false, Deny, nil
}
