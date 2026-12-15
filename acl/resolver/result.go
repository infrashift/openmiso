// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package resolver

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// Result is the authorizer of a token and the identity of the token.
type Result struct {
	acl.Authorizer
	// ACLIdentity is the token or the identity that the token has.
	ACLIdentity structs.ACLIdentity
}

// AccessorID gives the AccessorID of the identity, or "" when the result
// has no identity.
func (a Result) AccessorID() string {
	if a.ACLIdentity == nil {
		return ""
	}
	return a.ACLIdentity.ID()
}

// Identity gives the identity of the token.
func (a Result) Identity() structs.ACLIdentity {
	return a.ACLIdentity
}

// NamespaceDecision gives the decision to read or write the namespace name
// of the partition itself (ADR-0024, ADR-0025).
func (a Result) NamespaceDecision(partition, name string, write bool) acl.EnforcementDecision {
	return acl.NamespaceDecisionOf(a.Authorizer, partition, name, write)
}

// PartitionDecision gives the decision to read or write the partition name
// itself (ADR-0025).
func (a Result) PartitionDecision(name string, write bool) acl.EnforcementDecision {
	return acl.PartitionDecisionOf(a.Authorizer, name, write)
}

// ToAllowAuthorizer gives an AllowAuthorizer that names the accessor in
// each permission error.
func (a Result) ToAllowAuthorizer() acl.AllowAuthorizer {
	return acl.AllowAuthorizer{Authorizer: a, AccessorID: a.AccessorID()}
}
