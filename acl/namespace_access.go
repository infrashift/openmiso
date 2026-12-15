// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// NamespaceDecider is an authorizer that knows the access to the namespaces
// themselves (ADR-0024, ADR-0025).
type NamespaceDecider interface {
	// NamespaceDecision gives the decision to read or write the namespace
	// name of the partition itself.
	NamespaceDecision(partition, name string, write bool) EnforcementDecision
}

// NamespaceDecision asks each authorizer of the chain. The first decision
// that is not Default wins.
func (c *ChainedAuthorizer) NamespaceDecision(partition, name string, write bool) EnforcementDecision {
	for _, authz := range c.chain {
		if d := NamespaceDecisionOf(authz, partition, name, write); d != Default {
			return d
		}
	}
	return Default
}

// NamespaceDecisionOf gives the decision of authz to read or write the
// namespace name of the partition. An authorizer without namespace rules
// gives Default. The function removes one AllowAuthorizer wrapper.
func NamespaceDecisionOf(authz Authorizer, partition, name string, write bool) EnforcementDecision {
	inner := authz
	if wrapper, ok := authz.(AllowAuthorizer); ok {
		inner = wrapper.Authorizer
	}
	if decider, ok := inner.(NamespaceDecider); ok {
		return decider.NamespaceDecision(partition, name, write)
	}
	return Default
}

// NamespaceReadAllowed gives a PermissionDeniedError when authz cannot read
// the namespace name of the partition. operator:read gives read access to
// each namespace. A namespace block that matches the name also gives read
// access, and a token can read its own namespace.
func NamespaceReadAllowed(authz Authorizer, partition, name string) error {
	if authz.OperatorRead(nil) == Allow || NamespaceDecisionOf(authz, partition, name, false) == Allow {
		return nil
	}
	return PermissionDeniedByACLUnnamed(authz, nil, ResourceOperator, AccessRead)
}

// NamespaceWriteAllowed gives a PermissionDeniedError when authz cannot
// create, change or delete the namespace name of the partition.
// operator:write gives write access to each namespace. A namespace block
// with policy "write" that matches the name also gives write access.
func NamespaceWriteAllowed(authz Authorizer, partition, name string) error {
	if authz.OperatorWrite(nil) == Allow || NamespaceDecisionOf(authz, partition, name, true) == Allow {
		return nil
	}
	return PermissionDeniedByACLUnnamed(authz, nil, ResourceOperator, AccessWrite)
}
