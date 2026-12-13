// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// AuthorizerContext holds more data for an authorizer to make a decision.
type AuthorizerContext struct {
	// Peer is the name of the peer that exports the resource.
	Peer string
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
