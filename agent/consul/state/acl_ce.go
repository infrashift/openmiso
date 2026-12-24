// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// updateTableIndexEntries sets the index of a table to modifyIndex, when it is
// higher.
func updateTableIndexEntries(tx WriteTxn, tableName string, modifyIndex uint64, _ *acl.EnterpriseMeta) error {
	if err := indexUpdateMaxTxn(tx, modifyIndex, tableName); err != nil {
		return fmt.Errorf("failed updating %s index: %w", tableName, err)
	}
	return nil
}

// aclPolicyGetByID gives the policy with the ID. An ID is unique in all
// namespaces. A nil entMeta finds the policy in each namespace. If not, the
// policy must be in the namespace of entMeta.
func aclPolicyGetByID(tx ReadTxn, id string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	watchCh, raw, err = tx.FirstWatch(tableACLPolicies, indexID, id)
	return watchCh, aclInNamespace(raw, entMeta), err
}

// aclInNamespace gives raw when it is in the partition and the namespace of
// entMeta, and nil when it is not. A nil entMeta and a wildcard match each
// value of its part.
func aclInNamespace(raw interface{}, entMeta *acl.EnterpriseMeta) interface{} {
	if raw == nil || entMeta == nil {
		return raw
	}
	obj, ok := raw.(enterpriseIndexable)
	assert.That(ok, "an ACL table holds values with a partition and a namespace")
	partition := strings.ToLower(entMeta.PartitionOrDefault())
	if partition != acl.WildcardPartitionName && strings.ToLower(obj.PartitionOrDefault()) != partition {
		return nil
	}
	ns := strings.ToLower(entMeta.NamespaceOrDefault())
	if ns != acl.WildcardName && strings.ToLower(obj.NamespaceOrDefault()) != ns {
		return nil
	}
	return raw
}

// aclListInNamespace gives an iterator that keeps the objects in the
// namespace of entMeta. A nil entMeta is the namespace default.
func aclListInNamespace(iter memdb.ResultIterator, err error, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	if err != nil {
		return nil, err
	}
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	return inTenancy(iter, entMeta.PartitionOrDefault(), entMeta.NamespaceOrDefault()), nil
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

// aclPolicyUpsertValidateEnterprise gives an error when the namespace of
// the policy cannot accept a write (ADR-0024).
func aclPolicyUpsertValidateEnterprise(tx ReadTxn, policy, _ *structs.ACLPolicy) error {
	return namespaceWriteCheckTxn(tx, &policy.EnterpriseMeta)
}

// ACLPolicyUpsertValidateEnterprise checks the enterprise data of a policy.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLPolicyUpsertValidateEnterprise(_, _ *structs.ACLPolicy) error {
	return nil
}

// ACL Token Functions

// aclTokenGetFromIndex gives the token with the ID in the index. A secret ID
// finds the token in each namespace, because the resolver does not know the
// namespace of a secret. An accessor ID uses aclInNamespace.
func aclTokenGetFromIndex(tx ReadTxn, id, index string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	watchCh, raw, err = tx.FirstWatch(tableACLTokens, index, id)
	if index == indexID {
		return watchCh, raw, err
	}
	return watchCh, aclInNamespace(raw, entMeta), err
}

// aclTokenListAll gives the tokens in the namespace of entMeta.
func aclTokenListAll(tx ReadTxn, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableACLTokens, indexID)
	return aclListInNamespace(iter, err, entMeta)
}

// aclTokenListByPolicy gives the tokens in the namespace of entMeta that
// link to the policy.
func aclTokenListByPolicy(tx ReadTxn, policy string, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableACLTokens, indexPolicies, Query{Value: policy})
	return aclListInNamespace(iter, err, entMeta)
}

// aclTokenListByRole gives the tokens in the namespace of entMeta that link
// to the role.
func aclTokenListByRole(tx ReadTxn, role string, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableACLTokens, indexRoles, Query{Value: role})
	return aclListInNamespace(iter, err, entMeta)
}

// aclTokenListByAuthMethod gives the tokens in the namespace of entMeta of
// the auth method in the namespace of methodMeta. A wildcard namespace in
// methodMeta gives the tokens of each auth method with the name.
func aclTokenListByAuthMethod(tx ReadTxn, authMethod string, methodMeta, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	if methodMeta == nil {
		methodMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := AuthMethodQuery{Value: authMethod, AuthMethodEntMeta: *methodMeta}
	// The key ends with the namespace. A wildcard gives a shorter key, so the
	// lookup uses the key as a prefix.
	iter, err := tx.Get(tableACLTokens, indexAuthMethod+"_prefix", q)
	if err != nil {
		return nil, err
	}
	// With a wildcard partition, the key has no namespace.
	if methodNS := methodMeta.NamespaceOrDefault(); methodMeta.PartitionOrDefault() == acl.WildcardPartitionName && methodNS != acl.WildcardName {
		iter = memdb.NewFilterIterator(iter, func(raw interface{}) bool {
			return !acl.EqualNamespaces(asType[*structs.ACLToken](raw).AuthMethodNamespace, methodNS)
		})
	}
	return aclListInNamespace(iter, nil, entMeta)
}

// aclTokenListByServiceName gives the tokens in the namespace of entMeta
// with a service identity of the service.
func aclTokenListByServiceName(tx ReadTxn, serviceName string, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	return tx.Get(tableACLTokens, indexServiceName, Query{Value: serviceName, EnterpriseMeta: *entMeta})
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

// aclTokenUpsertValidateEnterprise gives an error when the namespace of the
// token cannot accept a write. It also gives an error for a node identity of
// a token outside the namespace default (ADR-0024).
func aclTokenUpsertValidateEnterprise(tx WriteTxn, token, _ *structs.ACLToken) error {
	if err := namespaceWriteCheckTxn(tx, &token.EnterpriseMeta); err != nil {
		return err
	}
	return checkNodeIdentityNamespace(len(token.NodeIdentities), &token.EnterpriseMeta)
}

// checkNodeIdentityNamespace gives an error when an object outside the
// namespace default has node identities. A node identity gives node write
// access, and only a token in default can get it (ADR-0024).
func checkNodeIdentityNamespace(count int, entMeta *acl.EnterpriseMeta) error {
	if count == 0 || entMeta.InDefaultNamespace() {
		return nil
	}
	return fmt.Errorf("node identities are only allowed in the namespace default, not in %q", entMeta.NamespaceOrDefault())
}

// ACLTokenUpsertValidateEnterprise checks the enterprise data of a token.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLTokenUpsertValidateEnterprise(_, _ *structs.ACLToken) error {
	return nil
}

// ACL Role Functions

// aclRoleGetByID gives the role with the ID. See aclPolicyGetByID.
func aclRoleGetByID(tx ReadTxn, id string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	watchCh, raw, err = tx.FirstWatch(tableACLRoles, indexID, id)
	return watchCh, aclInNamespace(raw, entMeta), err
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

// aclRoleUpsertValidateEnterprise gives an error when the namespace of the
// role cannot accept a write. It also gives an error for a node identity of a
// role outside the namespace default (ADR-0024).
func aclRoleUpsertValidateEnterprise(tx WriteTxn, role, _ *structs.ACLRole) error {
	if err := namespaceWriteCheckTxn(tx, &role.EnterpriseMeta); err != nil {
		return err
	}
	return checkNodeIdentityNamespace(len(role.NodeIdentities), &role.EnterpriseMeta)
}

// ACLRoleUpsertValidateEnterprise checks the enterprise data of a role.
// TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLRoleUpsertValidateEnterprise(_, _ *structs.ACLRole) error {
	return nil
}

// ACL Binding Rule Functions

// aclBindingRuleGetByID gives the binding rule with the ID. See
// aclPolicyGetByID.
func aclBindingRuleGetByID(tx ReadTxn, id string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	watchCh, raw, err = tx.FirstWatch(tableACLBindingRules, indexID, id)
	return watchCh, aclInNamespace(raw, entMeta), err
}

// aclBindingRuleList gives the binding rules in the namespace of entMeta.
func aclBindingRuleList(tx ReadTxn, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableACLBindingRules, indexID)
	return aclListInNamespace(iter, err, entMeta)
}

// aclBindingRuleListByAuthMethod gives the binding rules of the auth method
// in the namespace of entMeta. A binding rule is in the namespace of its auth
// method.
func aclBindingRuleListByAuthMethod(tx ReadTxn, method string, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	return tx.Get(tableACLBindingRules, indexAuthMethod, Query{Value: method, EnterpriseMeta: *entMeta})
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

// aclBindingRuleUpsertValidateEnterprise gives an error when the namespace
// of the binding rule cannot accept a write (ADR-0024).
func aclBindingRuleUpsertValidateEnterprise(tx ReadTxn, rule, _ *structs.ACLBindingRule) error {
	return namespaceWriteCheckTxn(tx, &rule.EnterpriseMeta)
}

// ACLBindingRuleUpsertValidateEnterprise checks the enterprise data of a
// binding rule. TODO(ADR-0013): Phase 7 adds the checks.
func (s *Store) ACLBindingRuleUpsertValidateEnterprise(_, _ *structs.ACLBindingRule) error {
	return nil
}

// ACL Auth Method Functions

// aclAuthMethodGetByName gives the auth method with the name in the
// namespace of entMeta. A nil entMeta is the namespace default.
func aclAuthMethodGetByName(tx ReadTxn, method string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	return tx.FirstWatch(tableACLAuthMethods, indexID, Query{Value: method, EnterpriseMeta: *entMeta})
}

// aclAuthMethodList gives the auth methods in the namespace of entMeta.
func aclAuthMethodList(tx ReadTxn, entMeta *acl.EnterpriseMeta) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableACLAuthMethods, indexID)
	return aclListInNamespace(iter, err, entMeta)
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

// aclAuthMethodUpsertValidateEnterprise gives an error when the namespace
// of the auth method cannot accept a write. It also gives an error for the
// namespace rules of an auth method outside the namespace default
// (ADR-0024).
func aclAuthMethodUpsertValidateEnterprise(tx ReadTxn, method, _ *structs.ACLAuthMethod) error {
	if err := namespaceWriteCheckTxn(tx, &method.EnterpriseMeta); err != nil {
		return err
	}
	if len(method.NamespaceRules) > 0 && !method.InDefaultNamespace() {
		return fmt.Errorf("only an auth method in the namespace default can have namespace rules")
	}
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
	methodMeta := t.AuthMethodMeta()
	addTenancy(&b, methodMeta.PartitionOrDefault(), methodMeta.NamespaceOrDefault())
	return b.Bytes(), nil
}
