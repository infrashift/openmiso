// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// enterprisePolicyAuthorizer stub
type enterprisePolicyAuthorizer struct{}

func (authz *enterprisePolicyAuthorizer) init(*Config) {
	// nothing to do
}

func (authz *enterprisePolicyAuthorizer) enforce(_ *EnterpriseRule, _ *AuthorizerContext) EnforcementDecision {
	return Default
}

// NewPolicyAuthorizer merges the policies and gives an Authorizer for them.
// The top-level rules apply only in the partition and the namespace of the
// token, so each token gets a partitionedAuthorizer (ADR-0024, ADR-0025).
func NewPolicyAuthorizer(policies []*Policy, entConfig *Config) (Authorizer, error) {
	merged := MergePolicies(policies)
	return newPartitionedAuthorizer(merged, tokenPartition(entConfig), tokenNamespace(entConfig), entConfig)
}

// tokenPartition gives the normal form of the partition of the token of the
// configuration. A nil conf gives "".
func tokenPartition(conf *Config) string {
	if conf == nil {
		return ""
	}
	return NormalizePartition(conf.TokenPartition)
}

// tokenNamespace gives the normal form of the namespace of the token of the
// configuration. A nil conf gives "".
func tokenNamespace(conf *Config) string {
	if conf == nil {
		return ""
	}
	return NormalizeNamespace(conf.TokenNamespace)
}

// NewPolicyAuthorizerWithDefaults gives a ChainedAuthorizer. The first
// authorizer has the merged policies, and defaultAuthz is the second.
func NewPolicyAuthorizerWithDefaults(defaultAuthz Authorizer, policies []*Policy, entConfig *Config) (Authorizer, error) {
	authz, err := NewPolicyAuthorizer(policies, entConfig)
	if err != nil {
		return nil, err
	}

	return NewChainedAuthorizer([]Authorizer{authz, defaultAuthz}), nil
}
