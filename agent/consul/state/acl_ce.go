// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// updateTableIndexEntries sets the index of a table to modifyIndex, when it is
// higher.
func updateTableIndexEntries(tx WriteTxn, tableName string, modifyIndex uint64, _ *acl.EnterpriseMeta) error {
	if err := indexUpdateMaxTxn(tx, modifyIndex, tableName); err != nil {
		return fmt.Errorf("failed updating %s index: %w", tableName, err)
	}
	return nil
}

// aclPolicyGetByID gives the policy with the ID.
func aclPolicyGetByID(tx ReadTxn, id string, _ *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableACLPolicies, indexID, id)
}

// aclPolicyDeleteWithPolicy deletes a policy and sets the policies index.
func aclPolicyDeleteWithPolicy(tx WriteTxn, policy *structs.ACLPolicy, idx uint64) error {
	if err := tx.Delete(tableACLPolicies, policy); err != nil {
		return fmt.Errorf("failed deleting acl policy: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, tableACLPolicies); err != nil {
		return fmt.Errorf("failed updating acl policies index: %w", err)
	}
	return nil
}

// aclPolicyMaxIndex gives the index of the policies table.
func aclPolicyMaxIndex(tx ReadTxn, _ *structs.ACLPolicy, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableACLPolicies)
}

// aclPolicyUpsertValidateEnterprise checks the enterprise data of a policy.
// TODO(ADR-0013): Phase 7 adds the checks.
func aclPolicyUpsertValidateEnterprise(_ ReadTxn, _, _ *structs.ACLPolicy) error {
	return nil
}

// ACLPolicyUpsertValidateEnterprise checks the enterprise data of a policy.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLPolicyUpsertValidateEnterprise(_, _ *structs.ACLPolicy) error {
	return nil
}

// ACL Token Functions

// aclTokenGetFromIndex gives the token with the ID in the index.
func aclTokenGetFromIndex(tx ReadTxn, id, index string, _ *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableACLTokens, index, id)
}

// aclTokenListAll gives all the tokens.
func aclTokenListAll(tx ReadTxn, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLTokens, indexID)
}

// aclTokenListByPolicy gives the tokens that link to the policy.
func aclTokenListByPolicy(tx ReadTxn, policy string, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLTokens, indexPolicies, Query{Value: policy})
}

// aclTokenListByRole gives the tokens that link to the role.
func aclTokenListByRole(tx ReadTxn, role string, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLTokens, indexRoles, Query{Value: role})
}

// aclTokenListByAuthMethod gives the tokens of the auth method.
func aclTokenListByAuthMethod(tx ReadTxn, authMethod string, _, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLTokens, indexAuthMethod, AuthMethodQuery{Value: authMethod})
}

// aclTokenListByServiceName gives the tokens with a service identity of the
// service.
func aclTokenListByServiceName(tx ReadTxn, serviceName string, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLTokens, indexServiceName, Query{Value: serviceName})
}

// aclTokenDeleteWithToken deletes a token and sets the tokens index.
func aclTokenDeleteWithToken(tx WriteTxn, token *structs.ACLToken, idx uint64) error {
	if err := tx.Delete(tableACLTokens, token); err != nil {
		return fmt.Errorf("failed deleting acl token: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, tableACLTokens); err != nil {
		return fmt.Errorf("failed updating acl tokens index: %w", err)
	}
	return nil
}

// aclTokenMaxIndex gives the index of the tokens table.
func aclTokenMaxIndex(tx ReadTxn, _ *structs.ACLToken, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableACLTokens)
}

// aclTokenUpsertValidateEnterprise checks the enterprise data of a token.
// TODO(ADR-0013): Phase 7 adds the checks.
func aclTokenUpsertValidateEnterprise(_ WriteTxn, _, _ *structs.ACLToken) error {
	return nil
}

// ACLTokenUpsertValidateEnterprise checks the enterprise data of a token.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLTokenUpsertValidateEnterprise(_, _ *structs.ACLToken) error {
	return nil
}

// ACL Role Functions

// aclRoleGetByID gives the role with the ID.
func aclRoleGetByID(tx ReadTxn, id string, _ *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableACLRoles, indexID, id)
}

// aclRoleDeleteWithRole deletes a role and sets the roles index.
func aclRoleDeleteWithRole(tx WriteTxn, role *structs.ACLRole, idx uint64) error {
	if err := tx.Delete(tableACLRoles, role); err != nil {
		return fmt.Errorf("failed deleting acl role: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, tableACLRoles); err != nil {
		return fmt.Errorf("failed updating acl roles index: %w", err)
	}
	return nil
}

// aclRoleMaxIndex gives the index of the roles table.
func aclRoleMaxIndex(tx ReadTxn, _ *structs.ACLRole, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableACLRoles)
}

// aclRoleUpsertValidateEnterprise checks the enterprise data of a role.
// TODO(ADR-0013): Phase 7 adds the checks.
func aclRoleUpsertValidateEnterprise(_ WriteTxn, _, _ *structs.ACLRole) error {
	return nil
}

// ACLRoleUpsertValidateEnterprise checks the enterprise data of a role.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLRoleUpsertValidateEnterprise(_, _ *structs.ACLRole) error {
	return nil
}

// ACL Binding Rule Functions

// aclBindingRuleGetByID gives the binding rule with the ID.
func aclBindingRuleGetByID(tx ReadTxn, id string, _ *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableACLBindingRules, indexID, id)
}

// aclBindingRuleList gives all the binding rules.
func aclBindingRuleList(tx ReadTxn, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLBindingRules, indexID)
}

// aclBindingRuleListByAuthMethod gives the binding rules of the auth method.
func aclBindingRuleListByAuthMethod(tx ReadTxn, method string, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLBindingRules, indexAuthMethod, Query{Value: method})
}

// aclBindingRuleDeleteWithRule deletes a binding rule and sets the binding
// rules index.
func aclBindingRuleDeleteWithRule(tx WriteTxn, rule *structs.ACLBindingRule, idx uint64) error {
	if err := tx.Delete(tableACLBindingRules, rule); err != nil {
		return fmt.Errorf("failed deleting acl binding rule: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, tableACLBindingRules); err != nil {
		return fmt.Errorf("failed updating acl binding rules index: %w", err)
	}
	return nil
}

// aclBindingRuleMaxIndex gives the index of the binding rules table.
func aclBindingRuleMaxIndex(tx ReadTxn, _ *structs.ACLBindingRule, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableACLBindingRules)
}

// aclBindingRuleUpsertValidateEnterprise checks the enterprise data of a
// binding rule. TODO(ADR-0013): Phase 7 adds the checks.
func aclBindingRuleUpsertValidateEnterprise(_ ReadTxn, _, _ *structs.ACLBindingRule) error {
	return nil
}

// ACLBindingRuleUpsertValidateEnterprise checks the enterprise data of a
// binding rule. TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLBindingRuleUpsertValidateEnterprise(_, _ *structs.ACLBindingRule) error {
	return nil
}

// ACL Auth Method Functions

// aclAuthMethodGetByName gives the auth method with the name.
func aclAuthMethodGetByName(tx ReadTxn, method string, _ *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableACLAuthMethods, indexID, Query{Value: method})
}

// aclAuthMethodList gives all the auth methods.
func aclAuthMethodList(tx ReadTxn, _ *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	return tx.Get(tableACLAuthMethods, indexID)
}

// aclAuthMethodDeleteWithMethod deletes an auth method and sets the auth
// methods index.
func aclAuthMethodDeleteWithMethod(tx WriteTxn, method *structs.ACLAuthMethod, idx uint64) error {
	if err := tx.Delete(tableACLAuthMethods, method); err != nil {
		return fmt.Errorf("failed deleting acl auth method: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, tableACLAuthMethods); err != nil {
		return fmt.Errorf("failed updating acl auth methods index: %w", err)
	}
	return nil
}

// aclAuthMethodMaxIndex gives the index of the auth methods table.
func aclAuthMethodMaxIndex(tx ReadTxn, _ *structs.ACLAuthMethod, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableACLAuthMethods)
}

// aclAuthMethodUpsertValidateEnterprise checks the enterprise data of an auth
// method. TODO(ADR-0013): Phase 7 adds the checks.
func aclAuthMethodUpsertValidateEnterprise(_ ReadTxn, _, _ *structs.ACLAuthMethod) error {
	return nil
}

// ACLAuthMethodUpsertValidateEnterprise checks the enterprise data of an auth
// method. TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLAuthMethodUpsertValidateEnterprise(_, _ *structs.ACLAuthMethod) error {
	return nil
}

// indexAuthMethodFromACLToken gives the index key of the auth method of a
// token.
func indexAuthMethodFromACLToken(t *structs.ACLToken) ([]byte, error) {
	if t.AuthMethod == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(t.AuthMethod))

	return b.Bytes(), nil
}
