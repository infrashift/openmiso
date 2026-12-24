// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"fmt"

	"github.com/hashicorp/go-bexpr"
	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
)

func (a *ACL) tokenUpsertValidateEnterprise(token *structs.ACLToken, existing *structs.ACLToken) error {
	state := a.srv.fsm.State()
	return state.ACLTokenUpsertValidateEnterprise(token, existing)
}

func (a *ACL) policyUpsertValidateEnterprise(policy *structs.ACLPolicy, existing *structs.ACLPolicy) error {
	state := a.srv.fsm.State()
	return state.ACLPolicyUpsertValidateEnterprise(policy, existing)
}

func (a *ACL) roleUpsertValidateEnterprise(role *structs.ACLRole, existing *structs.ACLRole) error {
	state := a.srv.fsm.State()
	return state.ACLRoleUpsertValidateEnterprise(role, existing)
}

// tokenListMethodMeta gives the partition and the namespace of the auth method
// for the filter of a token list. An auth method in default can make tokens in
// each namespace. So a request without the namespace of the auth method gets
// the tokens of the auth methods with the name in each namespace (ADR-0024).
func tokenListMethodMeta(args *structs.ACLTokenListRequest) *acl.EnterpriseMeta {
	entMeta := &acl.EnterpriseMeta{Partition: args.PartitionOrDefault(), Namespace: args.AuthMethodNamespace}
	if entMeta.Namespace == "" {
		entMeta.Namespace = acl.WildcardName
	}
	return entMeta
}

// enterpriseAuthMethodValidation refuses an auth method of the type oidc without
// MaxTokenTTL. The token of a person must expire (ADR-0029).
func enterpriseAuthMethodValidation(method *structs.ACLAuthMethod, validator authmethod.Validator) error {
	if method.Type == oidcMethodType && method.MaxTokenTTL == 0 {
		return errors.New("Invalid Auth Method: MaxTokenTTL is required for the type oidc") //nolint:staticcheck // ST1005: the same form as the other errors of an auth method.
	}
	return validateNamespaceRules(method.NamespaceRules, validator)
}

// validateNamespaceRules refuses a namespace rule without a bind namespace, or
// with a selector that does not compile for the identity of the auth method.
// Without this check, such a rule does not match a login, and no error
// tells the operator.
func validateNamespaceRules(rules []*structs.ACLAuthMethodNamespaceRule, validator authmethod.Validator) error {
	if len(rules) == 0 {
		return nil
	}
	fields := validator.NewIdentity().SelectableFields
	for i, rule := range rules {
		if rule == nil || rule.BindNamespace == "" {
			return fmt.Errorf("Invalid Auth Method: namespace rule %d has no BindNamespace", i+1) //nolint:staticcheck // ST1005: the same form as the other errors of an auth method.
		}
		if rule.Selector == "" {
			continue
		}
		if _, err := bexpr.CreateEvaluatorForType(rule.Selector, nil, fields); err != nil {
			return fmt.Errorf("Invalid Auth Method: the Selector of namespace rule %d is not correct: %w", i+1, err) //nolint:staticcheck // ST1005: the same form as the other errors of an auth method.
		}
	}
	return nil
}

func getTokenNamespaceDefaults(ws memdb.WatchSet, state *state.Store, entMeta *acl.EnterpriseMeta) ([]string, []string, error) {
	return nil, nil, nil
}
