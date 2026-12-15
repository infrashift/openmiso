// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// PartitionDecider is an authorizer that knows the access to the partitions
// themselves (ADR-0025).
type PartitionDecider interface {
	// PartitionDecision gives the decision to read or write the partition
	// name itself.
	PartitionDecision(name string, write bool) EnforcementDecision
}

// PartitionDecision asks each authorizer of the chain. The first decision
// that is not Default wins.
func (c *ChainedAuthorizer) PartitionDecision(name string, write bool) EnforcementDecision {
	for _, authz := range c.chain {
		if d := PartitionDecisionOf(authz, name, write); d != Default {
			return d
		}
	}
	return Default
}

// PartitionDecisionOf gives the decision of authz to read or write the
// partition name. An authorizer without partition rules gives Default. The
// function removes one AllowAuthorizer wrapper.
func PartitionDecisionOf(authz Authorizer, name string, write bool) EnforcementDecision {
	inner := authz
	if wrapper, ok := authz.(AllowAuthorizer); ok {
		inner = wrapper.Authorizer
	}
	if decider, ok := inner.(PartitionDecider); ok {
		return decider.PartitionDecision(name, write)
	}
	return Default
}

// PartitionReadAllowed gives a PermissionDeniedError when authz cannot read
// the partition name. operator:read gives read access to each partition,
// and a token can read its own partition (from the documents).
func PartitionReadAllowed(authz Authorizer, name string) error {
	if authz.OperatorRead(nil) == Allow || PartitionDecisionOf(authz, name, false) == Allow {
		return nil
	}
	return PermissionDeniedByACLUnnamed(authz, nil, ResourceOperator, AccessRead)
}

// PartitionWriteAllowed gives a PermissionDeniedError when authz cannot
// create, change or delete the partition name. Only operator:write gives
// write access (from the documents).
func PartitionWriteAllowed(authz Authorizer, _ string) error {
	if authz.OperatorWrite(nil) == Allow {
		return nil
	}
	return PermissionDeniedByACLUnnamed(authz, nil, ResourceOperator, AccessWrite)
}
