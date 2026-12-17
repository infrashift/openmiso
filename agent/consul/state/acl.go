// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package state is the memdb state store of the servers.
package state

import (
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// aclBootstrapIndexKey is the index table key that records the ACL
// bootstrap.
const aclBootstrapIndexKey = "acl-token-bootstrap"

// aclLookupBy tells how a lookup finds a policy or a role.
type aclLookupBy int

const (
	// lookupByID finds the policy or role with the ID.
	lookupByID aclLookupBy = iota
	// lookupByName finds the policy or role with the name.
	lookupByName
)

// aclLinkKind tells the target of an ACL link.
type aclLinkKind int

const (
	// linkPolicy is a link to a policy.
	linkPolicy aclLinkKind = iota
	// linkRole is a link to a role.
	linkRole
)

// plural gives the name of the link targets for error texts.
func (k aclLinkKind) plural() string {
	if k == linkRole {
		return "roles"
	}
	return "policies"
}

// singular gives the name of one link target for error texts.
func (k aclLinkKind) singular() string {
	if k == linkRole {
		return "role"
	}
	return "policy"
}

// aclLink is a link from a token or a role to a policy or a role. All link
// types have the fields of aclLinkFields.
type aclLink interface {
	structs.ACLTokenPolicyLink | structs.ACLTokenRoleLink | structs.ACLRolePolicyLink
}

// aclLinkFields has the fields of each aclLink type.
type aclLinkFields struct {
	ID   string
	Name string
}

// ACLTokens gives the tokens for a snapshot.
func (s *Snapshot) ACLTokens() (memdb.ResultIterator, error) {
	return s.tx.Get(tableACLTokens, indexID)
}

// ACLToken restores a token from a snapshot. For other writes, use
// ACLTokenSet.
func (s *Restore) ACLToken(token *structs.ACLToken) error {
	return aclTokenInsert(s.tx, token)
}

// ACLPolicies gives the policies for a snapshot.
func (s *Snapshot) ACLPolicies() (memdb.ResultIterator, error) {
	return s.tx.Get(tableACLPolicies, indexID)
}

// ACLPolicy restores a policy from a snapshot.
func (s *Restore) ACLPolicy(policy *structs.ACLPolicy) error {
	return aclPolicyInsert(s.tx, policy)
}

// ACLRoles gives the roles for a snapshot.
func (s *Snapshot) ACLRoles() (memdb.ResultIterator, error) {
	return s.tx.Get(tableACLRoles, indexID)
}

// ACLRole restores a role from a snapshot.
func (s *Restore) ACLRole(role *structs.ACLRole) error {
	return aclRoleInsert(s.tx, role)
}

// ACLBindingRules gives the binding rules for a snapshot.
func (s *Snapshot) ACLBindingRules() (memdb.ResultIterator, error) {
	return s.tx.Get(tableACLBindingRules, indexID)
}

// ACLBindingRule restores a binding rule from a snapshot.
func (s *Restore) ACLBindingRule(rule *structs.ACLBindingRule) error {
	return aclBindingRuleInsert(s.tx, rule)
}

// ACLAuthMethods gives the auth methods for a snapshot.
func (s *Snapshot) ACLAuthMethods() (memdb.ResultIterator, error) {
	return s.tx.Get(tableACLAuthMethods, indexID)
}

// ACLAuthMethod restores an auth method from a snapshot.
func (s *Restore) ACLAuthMethod(method *structs.ACLAuthMethod) error {
	return aclAuthMethodInsert(s.tx, method)
}

// ACLBootstrap writes the first management token of the cluster one time.
// A second bootstrap needs resetIndex, which must be the index of the first
// bootstrap.
func (s *Store) ACLBootstrap(idx, resetIndex uint64, token *structs.ACLToken) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := tx.First(tableIndex, indexID, aclBootstrapIndexKey)
	if err != nil {
		return fmt.Errorf("bootstrap check failed: %w", err)
	}
	if existing != nil {
		if resetIndex == 0 {
			return structs.ACLBootstrapNotAllowedErr
		}
		if resetIndex != asType[*IndexEntry](existing).Value {
			return structs.ACLBootstrapInvalidResetIndexErr
		}
	}

	if setErr := aclTokenSetTxn(tx, idx, token, ACLTokenSetOptions{}); setErr != nil {
		return fmt.Errorf("failed inserting bootstrap token: %w", setErr)
	}
	if insertErr := tx.Insert(tableIndex, &IndexEntry{Key: aclBootstrapIndexKey, Value: idx}); insertErr != nil {
		return fmt.Errorf("failed to mark ACL bootstrapping as complete: %w", insertErr)
	}
	return tx.Commit()
}

// CanBootstrapACLToken tells if a bootstrap is possible. After a bootstrap,
// it gives the reset index.
func (s *Store) CanBootstrapACLToken() (canBootstrap bool, resetIndex uint64, err error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	out, err := tx.First(tableIndex, indexID, aclBootstrapIndexKey)
	if err != nil {
		return false, 0, err
	}
	if out == nil {
		return true, 0, nil
	}
	return false, asType[*IndexEntry](out).Value, nil
}

// linkTargetName gives the name of the policy or role with the ID. found is
// false when there is no such policy or role. It reads the stored object,
// because the links of a role do not change its name. The owner of a link in
// the namespace of entMeta can link a target of that namespace or of the
// namespace default (ADR-0024).
func linkTargetName(tx ReadTxn, kind aclLinkKind, id string, entMeta *acl.EnterpriseMeta) (name string, found bool, err error) {
	var raw interface{}
	if kind == linkRole {
		_, raw, err = aclRoleGetByID(tx, id, nil)
	} else {
		_, raw, err = aclPolicyGetByID(tx, id, nil)
	}
	if err != nil {
		return "", false, fmt.Errorf("failed acl %s lookup: %w", kind.singular(), err)
	}
	if raw == nil || !linkTargetInScope(raw, entMeta) {
		return "", false, nil
	}
	if kind == linkRole {
		return asType[*structs.ACLRole](raw).Name, true, nil
	}
	return asType[*structs.ACLPolicy](raw).Name, true, nil
}

// linkTargetInScope reports whether the owner of a link in the partition and
// the namespace of entMeta can link the target raw. A nil entMeta is the
// namespace default of the default partition. The target must be in the
// partition of the owner (ADR-0025). In the partition, it must be in the
// namespace of the owner or in the namespace default (ADR-0024).
func linkTargetInScope(raw interface{}, entMeta *acl.EnterpriseMeta) bool {
	target, ok := raw.(enterpriseIndexable)
	assert.That(ok, "an ACL link target has a partition and a namespace")
	ownerPartition := ""
	if entMeta != nil {
		ownerPartition = entMeta.PartitionOrEmpty()
	}
	if acl.NormalizePartition(target.PartitionOrDefault()) != ownerPartition {
		return false
	}
	targetNS := acl.NormalizeNamespace(target.NamespaceOrDefault())
	if targetNS == "" {
		return true
	}
	return entMeta != nil && targetNS == entMeta.NamespaceOrEmpty()
}

// resolveLinks sets the name of each link from its ID before a write. It
// changes links in place, so the caller must own them. With allowMissing, a
// link to a target that does not exist stays. numValid is the number of links with a
// target.
func resolveLinks[T aclLink](
	tx ReadTxn,
	links []T,
	kind aclLinkKind,
	owner string,
	allowMissing bool,
	entMeta *acl.EnterpriseMeta,
) (numValid int, err error) {
	for i := range links {
		link := aclLinkFields(links[i])
		if link.ID == "" {
			return 0, fmt.Errorf("encountered a %s with %s linked by name in the state store", owner, kind.plural())
		}

		name, found, lookupErr := linkTargetName(tx, kind, link.ID, entMeta)
		if lookupErr != nil {
			return 0, lookupErr
		}
		if !found {
			if !allowMissing {
				return 0, fmt.Errorf("no such %s with ID: %s", kind.singular(), link.ID)
			}
			continue
		}
		links[i] = T(aclLinkFields{ID: link.ID, Name: name})
		numValid++
	}
	return numValid, nil
}

// currentLinks gives the links with the current names of their targets,
// without the links to deleted targets. A target can get a new name or go
// away after the write of the link. When no link changes, changed is false
// and the result is links. The function does not change links, because
// memdb holds them.
func currentLinks[T aclLink](
	tx ReadTxn,
	links []T,
	kind aclLinkKind,
	owner string,
	entMeta *acl.EnterpriseMeta,
) (out []T, changed bool, err error) {
	for i := range links {
		link := aclLinkFields(links[i])
		if link.ID == "" {
			return nil, false, fmt.Errorf("detected corrupted %s within the state store - missing %s link ID", owner, kind.singular())
		}

		name, found, lookupErr := linkTargetName(tx, kind, link.ID, entMeta)
		if lookupErr != nil {
			return nil, false, lookupErr
		}
		if out == nil && found && name == link.Name {
			continue
		}
		if out == nil {
			// The first change: copy the links before it.
			out = make([]T, i, len(links))
			copy(out, links[:i])
		}
		if found {
			out = append(out, T(aclLinkFields{ID: link.ID, Name: name}))
		}
	}
	if out == nil {
		return links, false, nil
	}
	return out, true, nil
}

// fixupTokenLinks gives the token with the current names of its policies
// and roles. When a name changes, the result is a new token, so the token
// in memdb stays the same.
func fixupTokenLinks(tx ReadTxn, original *structs.ACLToken) (*structs.ACLToken, error) {
	policies, policiesChanged, err := currentLinks(tx, original.Policies, linkPolicy, "token", &original.EnterpriseMeta)
	if err != nil {
		return nil, err
	}
	roles, rolesChanged, err := currentLinks(tx, original.Roles, linkRole, "token", &original.EnterpriseMeta)
	if err != nil {
		return nil, err
	}
	if !policiesChanged && !rolesChanged {
		return original, nil
	}

	clone := *original
	clone.Policies = policies
	clone.Roles = roles
	return &clone, nil
}

// fixupRolePolicyLinks gives the role with the current names of its
// policies. When a name changes, the result is a new role, so the role in
// memdb stays the same.
func fixupRolePolicyLinks(tx ReadTxn, original *structs.ACLRole) (*structs.ACLRole, error) {
	policies, changed, err := currentLinks(tx, original.Policies, linkPolicy, "role", &original.EnterpriseMeta)
	if err != nil || !changed {
		return original, err
	}
	clone := *original
	clone.Policies = policies
	return &clone, nil
}

// checkIdentities gives an error for a service identity without a name and
// for a node identity without a name or a datacenter. It also gives an error for
// a templated policy without the name of the template.
func checkIdentities(owner string, services structs.ACLServiceIdentities, nodes structs.ACLNodeIdentities, templated structs.ACLTemplatedPolicies) error {
	for _, svcid := range services {
		if svcid.ServiceName == "" {
			return fmt.Errorf("encountered a %s with an empty service identity name in the state store", owner)
		}
	}
	for _, nodeid := range nodes {
		if nodeid.NodeName == "" {
			return fmt.Errorf("encountered a %s with an empty node identity name in the state store", owner)
		}
		if nodeid.Datacenter == "" {
			return fmt.Errorf("encountered a %s with an empty node identity datacenter in the state store", owner)
		}
	}
	for _, t := range templated {
		if t == nil || t.TemplateName == "" {
			return fmt.Errorf("encountered a %s with a templated policy without a template name in the state store", owner)
		}
	}
	return nil
}

// ACLTokenSet writes one token with the default options.
func (s *Store) ACLTokenSet(idx uint64, token *structs.ACLToken) error {
	return s.ACLTokenBatchSet(idx, structs.ACLTokens{token}, ACLTokenSetOptions{})
}

// ACLTokenSetOptions are the options of a token write.
type ACLTokenSetOptions struct {
	// CAS writes the token only when its ModifyIndex is the index of the
	// stored token. A ModifyIndex of 0 writes only a new token.
	CAS bool
	// AllowMissingPolicyAndRoleIDs keeps the links to policies and roles
	// that do not exist.
	AllowMissingPolicyAndRoleIDs bool
	// ProhibitUnprivileged refuses a token without a policy, a role or an
	// identity.
	ProhibitUnprivileged bool
	// FromReplication marks a write of a replicated token.
	FromReplication bool
}

// ACLTokenBatchSet writes the tokens in one transaction.
func (s *Store) ACLTokenBatchSet(idx uint64, tokens structs.ACLTokens, opts ACLTokenSetOptions) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, token := range tokens {
		if err := aclTokenSetTxn(tx, idx, token, opts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// casSkipsWrite tells if a CAS write must not change the stored token. A
// ModifyIndex of 0 writes only a new token.
func casSkipsWrite(modifyIndex uint64, original *structs.ACLToken) bool {
	if original == nil {
		return modifyIndex != 0
	}
	return modifyIndex == 0 || modifyIndex != original.ModifyIndex
}

// aclTokenSetTxn writes a token in tx and sets its indexes.
func aclTokenSetTxn(tx WriteTxn, idx uint64, token *structs.ACLToken, opts ACLTokenSetOptions) error {
	assert.That(token != nil, "aclTokenSetTxn needs a token")
	if err := checkTokenFields(token, opts); err != nil {
		return err
	}

	_, existing, err := aclTokenGetFromIndex(tx, token.AccessorID, indexAccessor, nil)
	if err != nil {
		return fmt.Errorf("failed token lookup: %w", err)
	}
	var original *structs.ACLToken
	if existing != nil {
		original = asType[*structs.ACLToken](existing)
	}
	if opts.CAS && casSkipsWrite(token.ModifyIndex, original) {
		return nil
	}

	if entErr := aclTokenUpsertValidateEnterprise(tx, token, original); entErr != nil {
		return entErr
	}
	numValidLinks, err := resolveTokenLinks(tx, token, opts.AllowMissingPolicyAndRoleIDs)
	if err != nil {
		return err
	}
	if methodErr := checkTokenAuthMethod(tx, token, opts); methodErr != nil {
		return methodErr
	}
	if idErr := checkIdentities("token", token.ServiceIdentities, token.NodeIdentities, token.TemplatedPolicies); idErr != nil {
		return idErr
	}
	if opts.ProhibitUnprivileged && numValidLinks == 0 &&
		len(token.ServiceIdentities) == 0 && len(token.NodeIdentities) == 0 && len(token.TemplatedPolicies) == 0 {
		return ErrTokenHasNoPrivileges
	}
	if indexErr := setTokenIndexes(token, original, idx); indexErr != nil {
		return indexErr
	}

	token.SetHash(false)
	return aclTokenInsert(tx, token)
}

// checkTokenFields checks the IDs of the token. A replicated token must not
// be local.
func checkTokenFields(token *structs.ACLToken, opts ACLTokenSetOptions) error {
	if token.SecretID == "" {
		return ErrMissingACLTokenSecret
	}
	if token.AccessorID == "" {
		return ErrMissingACLTokenAccessor
	}
	if opts.FromReplication && token.Local {
		return errors.New("cannot replicate local tokens")
	}
	return nil
}

// resolveTokenLinks sets the names of the policies and roles of the token.
// numValid is the number of links with a target.
func resolveTokenLinks(tx ReadTxn, token *structs.ACLToken, allowMissing bool) (numValid int, err error) {
	numValidPolicies, err := resolveLinks(tx, token.Policies, linkPolicy, "token", allowMissing, &token.EnterpriseMeta)
	if err != nil {
		return 0, err
	}
	numValidRoles, err := resolveLinks(tx, token.Roles, linkRole, "token", allowMissing, &token.EnterpriseMeta)
	if err != nil {
		return 0, err
	}
	return numValidPolicies + numValidRoles, nil
}

// checkTokenAuthMethod checks that the auth method of the token exists. The
// auth method can be in another namespace than the token (ADR-0024). A
// replicated token has no check, because auth methods are local.
func checkTokenAuthMethod(tx ReadTxn, token *structs.ACLToken, opts ACLTokenSetOptions) error {
	if token.AuthMethod == "" || opts.FromReplication {
		return nil
	}
	// ToEnterpriseMeta gives the namespace of the auth method, not of the token.
	method, err := getAuthMethodWithTxn(tx, nil, token.AuthMethod, token.ToEnterpriseMeta())
	if err != nil {
		return err
	}
	if method == nil {
		return fmt.Errorf("no such auth method with Name: %s", token.AuthMethod)
	}
	return nil
}

// setTokenIndexes sets the create and change indexes of the token. The IDs
// of a stored token must not change.
func setTokenIndexes(token, original *structs.ACLToken, idx uint64) error {
	token.ModifyIndex = idx
	if original == nil {
		token.CreateIndex = idx
		return nil
	}
	if original.AccessorID != "" && token.AccessorID != original.AccessorID {
		return errors.New("the ACL Token AccessorID field is immutable")
	}
	if token.SecretID != original.SecretID {
		return errors.New("the ACL Token SecretID field is immutable")
	}
	token.CreateIndex = original.CreateIndex
	return nil
}

// ACLTokenGetBySecret gives the token with the secret ID.
func (s *Store) ACLTokenGetBySecret(ws memdb.WatchSet, secret string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLToken, error) {
	return s.aclTokenGet(ws, secret, indexID, entMeta)
}

// ACLTokenGetByAccessor gives the token with the accessor ID.
func (s *Store) ACLTokenGetByAccessor(ws memdb.WatchSet, accessor string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLToken, error) {
	return s.aclTokenGet(ws, accessor, indexAccessor, entMeta)
}

// aclTokenGet gives the token with the value in the index.
func (s *Store) aclTokenGet(ws memdb.WatchSet, value, index string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLToken, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	token, err := aclTokenGetTxn(tx, ws, value, index, entMeta)
	if err != nil {
		return 0, nil, err
	}
	return aclTokenMaxIndex(tx, token, entMeta), token, nil
}

// ACLTokenBatchGet gives the tokens with the accessor IDs. When a token does
// not exist, the result does not include it and there is no error.
func (s *Store) ACLTokenBatchGet(ws memdb.WatchSet, accessors []string) (uint64, structs.ACLTokens, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	tokens := make(structs.ACLTokens, 0, len(accessors))
	for _, accessor := range accessors {
		token, err := aclTokenGetTxn(tx, ws, accessor, indexAccessor, nil)
		if err != nil {
			return 0, nil, fmt.Errorf("failed acl token lookup: %w", err)
		}
		if token != nil {
			tokens = append(tokens, token)
		}
	}
	return maxIndexTxn(tx, tableACLTokens), tokens, nil
}

// aclTokenGetTxn gives the token with the value in the index, with the
// current names of its links.
func aclTokenGetTxn(tx ReadTxn, ws memdb.WatchSet, value, index string, entMeta *acl.EnterpriseMeta) (*structs.ACLToken, error) {
	watchCh, rawToken, err := aclTokenGetFromIndex(tx, value, index, entMeta)
	if err != nil {
		return nil, fmt.Errorf("failed acl token lookup: %w", err)
	}
	ws.Add(watchCh)

	if rawToken == nil {
		return nil, nil
	}
	return fixupTokenLinks(tx, asType[*structs.ACLToken](rawToken))
}

// ACLTokenListParameters are the filters of a token list. A list can use
// only one of Policy, Role, ServiceName and MethodName.
type ACLTokenListParameters struct {
	Local          bool
	Global         bool
	Policy         string
	Role           string
	ServiceName    string
	MethodName     string
	MethodMeta     *acl.EnterpriseMeta
	EnterpriseMeta *acl.EnterpriseMeta
}

// ACLTokenList gives the tokens that match the policy, the role and the
// auth method.
//
// Deprecated: use ACLTokenListWithParameters.
func (s *Store) ACLTokenList(ws memdb.WatchSet, local, global bool, policy, role, methodName string, methodMeta, entMeta *acl.EnterpriseMeta) (uint64, structs.ACLTokens, error) {
	return s.ACLTokenListWithParameters(ws, &ACLTokenListParameters{
		Local:          local,
		Global:         global,
		Policy:         policy,
		Role:           role,
		MethodName:     methodName,
		MethodMeta:     methodMeta,
		EnterpriseMeta: entMeta,
	})
}

// countSetFilters gives the number of the filters of the parameters that
// have a value.
func countSetFilters(params *ACLTokenListParameters) int {
	n := 0
	for _, filter := range []string{params.Policy, params.Role, params.MethodName, params.ServiceName} {
		if filter != "" {
			n++
		}
	}
	return n
}

// aclTokenListIter gives the iterator of the tokens that match the filter
// of the parameters. The caller makes sure that at most one filter has a
// value. byFilter is true when a filter has a value. Then the iterator does
// not apply the locality.
func aclTokenListIter(tx ReadTxn, params *ACLTokenListParameters) (iter memdb.ResultIterator, byFilter bool, err error) {
	switch {
	case params.Policy != "":
		iter, err = aclTokenListByPolicy(tx, params.Policy, params.EnterpriseMeta)
	case params.Role != "":
		iter, err = aclTokenListByRole(tx, params.Role, params.EnterpriseMeta)
	case params.MethodName != "":
		iter, err = aclTokenListByAuthMethod(tx, params.MethodName, params.MethodMeta, params.EnterpriseMeta)
	case params.ServiceName != "":
		iter, err = aclTokenListByServiceName(tx, params.ServiceName, params.EnterpriseMeta)
	case params.Global == params.Local:
		// Both true and both false give all tokens. The zero parameters list
		// all tokens.
		iter, err = aclTokenListAll(tx, params.EnterpriseMeta)
		return iter, false, err
	default:
		iter, err = aclTokenList(tx, params.EnterpriseMeta, params.Local)
		return iter, false, err
	}
	return iter, true, err
}

// ACLTokenListWithParameters gives the tokens that match the parameters.
func (s *Store) ACLTokenListWithParameters(ws memdb.WatchSet, params *ACLTokenListParameters) (uint64, structs.ACLTokens, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	assert.That(params != nil, "ACLTokenListWithParameters needs parameters")
	if countSetFilters(params) > 1 {
		return 0, nil, errors.New("can only filter by one of policy, role, serviceName, or methodName at a time")
	}
	iter, byFilter, err := aclTokenListIter(tx, params)
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl token lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	// A filtered list applies the locality here, when the parameters ask
	// for only one locality.
	filterLocality := byFilter && params.Global != params.Local

	var result structs.ACLTokens
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		token := asType[*structs.ACLToken](raw)
		if filterLocality && token.Local != params.Local {
			continue
		}
		fixed, fixErr := fixupTokenLinks(tx, token)
		if fixErr != nil {
			return 0, nil, fixErr
		}
		result = append(result, fixed)
	}
	return aclTokenMaxIndex(tx, nil, params.EnterpriseMeta), result, nil
}

// ACLTokenMinExpirationTime gives the first expiration time of the local or
// global tokens. Without such a token, it gives the zero time.
func (s *Store) ACLTokenMinExpirationTime(local bool) (time.Time, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	item, err := tx.First(tableACLTokens, expiresIndexName(local))
	if err != nil {
		return time.Time{}, fmt.Errorf("failed acl token listing: %w", err)
	}
	if item == nil {
		return time.Time{}, nil
	}

	token := asType[*structs.ACLToken](item)
	assert.That(token.ExpirationTime != nil, "the expires index holds only tokens with an expiration time")
	return *token.ExpirationTime, nil
}

// ACLTokenListExpired gives the local or global tokens that expired before
// asOf, at most limit of them. When the list has all such tokens, the
// result has the watch channel of the index.
func (s *Store) ACLTokenListExpired(local bool, asOf time.Time, limit int) (structs.ACLTokens, <-chan struct{}, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	iter, err := tx.Get(tableACLTokens, expiresIndexName(local))
	if err != nil {
		return nil, nil, fmt.Errorf("failed acl token listing: %w", err)
	}

	var tokens structs.ACLTokens
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		token := asType[*structs.ACLToken](raw)
		if token.ExpirationTime != nil && !token.ExpirationTime.Before(asOf) {
			return tokens, nil, nil
		}

		tokens = append(tokens, token)
		if len(tokens) >= limit {
			return tokens, nil, nil
		}
	}
	return tokens, iter.WatchCh(), nil
}

// expiresIndexName gives the name of the expires index of the local or
// global tokens.
func expiresIndexName(local bool) string {
	if local {
		return indexExpiresLocal
	}
	return indexExpiresGlobal
}

// ACLTokenDeleteByAccessor deletes the token with the accessor ID. When the
// token does not exist, there is no error.
func (s *Store) ACLTokenDeleteByAccessor(idx uint64, accessor string, entMeta *acl.EnterpriseMeta) error {
	return s.aclTokenDelete(idx, accessor, indexAccessor, entMeta)
}

// ACLTokenBatchDelete deletes the tokens with the accessor IDs in one
// transaction.
func (s *Store) ACLTokenBatchDelete(idx uint64, tokenIDs []string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, accessorID := range tokenIDs {
		if err := aclTokenDeleteTxn(tx, idx, accessorID, indexAccessor, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aclTokenDelete deletes the token with the value in the index.
func (s *Store) aclTokenDelete(idx uint64, value, index string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclTokenDeleteTxn(tx, idx, value, index, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// aclTokenDeleteTxn does the work of aclTokenDelete in tx. It does not
// delete the anonymous token.
func aclTokenDeleteTxn(tx WriteTxn, idx uint64, value, index string, entMeta *acl.EnterpriseMeta) error {
	_, raw, err := aclTokenGetFromIndex(tx, value, index, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl token lookup: %w", err)
	}
	if raw == nil {
		return nil
	}

	token := asType[*structs.ACLToken](raw)
	if token.AccessorID == acl.AnonymousTokenID {
		return errors.New("deletion of the builtin anonymous token is not permitted")
	}
	return aclTokenDeleteWithToken(tx, token, idx)
}

// aclTokenDeleteAllForAuthMethodTxn deletes the tokens of the auth method
// with the same locality as the method. The primary and a secondary
// datacenter can have a method with the same name. Then a delete of the
// local method must not delete the global tokens of the primary method.
func aclTokenDeleteAllForAuthMethodTxn(tx WriteTxn, idx uint64, methodName string, methodGlobalLocality bool, methodMeta *acl.EnterpriseMeta) error {
	iter, err := aclTokenListByAuthMethod(tx, methodName, methodMeta, methodMeta.WithWildcardNamespace())
	if err != nil {
		return fmt.Errorf("failed acl token lookup: %w", err)
	}

	// Collect first, because a delete changes the table of the iterator.
	var tokens structs.ACLTokens
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		token := asType[*structs.ACLToken](raw)
		if methodGlobalLocality == !token.Local {
			tokens = append(tokens, token)
		}
	}
	for _, token := range tokens {
		if deleteErr := aclTokenDeleteWithToken(tx, token, idx); deleteErr != nil {
			return deleteErr
		}
	}
	return nil
}

// ACLPolicyBatchSet writes the policies in one transaction.
func (s *Store) ACLPolicyBatchSet(idx uint64, policies structs.ACLPolicies) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, policy := range policies {
		if err := aclPolicySetTxn(tx, idx, policy); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ACLPolicySet writes one policy.
func (s *Store) ACLPolicySet(idx uint64, policy *structs.ACLPolicy) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclPolicySetTxn(tx, idx, policy); err != nil {
		return err
	}
	return tx.Commit()
}

// checkBuiltinPolicyChange gives an error when the write changes the rules
// or the datacenters of a builtin policy. Only the name and the description
// can change. The check compares with the rules in the binary, not the
// stored rules, so an upgrade can change the stored rules.
func checkBuiltinPolicyChange(policy *structs.ACLPolicy) error {
	builtinPolicy, ok := structs.ACLBuiltinPolicies[policy.ID]
	if !ok {
		return nil
	}
	if policy.Rules != builtinPolicy.Rules {
		return fmt.Errorf("changing the Rules for the builtin %s policy is not permitted", builtinPolicy.Name)
	}
	if len(policy.Datacenters) != 0 {
		return fmt.Errorf("changing the Datacenters of the builtin %s policy is not permitted", builtinPolicy.Name)
	}
	return nil
}

// aclPolicySetTxn writes a policy in tx and sets its indexes. The name must
// be free or belong to the same policy.
func aclPolicySetTxn(tx WriteTxn, idx uint64, policy *structs.ACLPolicy) error {
	if policy.ID == "" {
		return ErrMissingACLPolicyID
	}
	if policy.Name == "" {
		return ErrMissingACLPolicyName
	}

	_, existingRaw, err := aclPolicyGetByID(tx, policy.ID, nil)
	if err != nil {
		return err
	}
	var existing *structs.ACLPolicy
	if existingRaw != nil {
		existing = asType[*structs.ACLPolicy](existingRaw)
		if builtinErr := checkBuiltinPolicyChange(policy); builtinErr != nil {
			return builtinErr
		}
	}

	q := Query{Value: policy.Name, EnterpriseMeta: policy.EnterpriseMeta}
	nameMatch, err := tx.First(tableACLPolicies, indexName, q)
	if err != nil {
		return err
	}
	if nameMatch != nil && policy.ID != asType[*structs.ACLPolicy](nameMatch).ID {
		return fmt.Errorf("a policy with name %q already exists", policy.Name)
	}

	if entErr := aclPolicyUpsertValidateEnterprise(tx, policy, existing); entErr != nil {
		return entErr
	}

	policy.CreateIndex = idx
	if existing != nil {
		policy.CreateIndex = existing.CreateIndex
	}
	policy.ModifyIndex = idx
	return aclPolicyInsert(tx, policy)
}

// ACLPolicyGetByID gives the policy with the ID.
func (s *Store) ACLPolicyGetByID(ws memdb.WatchSet, id string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLPolicy, error) {
	return s.aclPolicyGet(ws, id, lookupByID, entMeta)
}

// ACLPolicyGetByName gives the policy with the name.
func (s *Store) ACLPolicyGetByName(ws memdb.WatchSet, name string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLPolicy, error) {
	return s.aclPolicyGet(ws, name, lookupByName, entMeta)
}

// aclPolicyGetByName gives the policy with the name. A nil entMeta is the
// default namespace of the default partition.
func aclPolicyGetByName(tx ReadTxn, name string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{Value: name, EnterpriseMeta: *entMeta}
	return tx.FirstWatch(tableACLPolicies, indexName, q)
}

// aclPolicyLookupTxn gives the policy with the ID or the name.
func aclPolicyLookupTxn(tx ReadTxn, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	if by == lookupByName {
		return aclPolicyGetByName(tx, value, entMeta)
	}
	return aclPolicyGetByID(tx, value, entMeta)
}

// ACLPolicyBatchGet gives the policies with the IDs. When a policy does not
// exist, there is no error. The index is always the index of the policies table.
func (s *Store) ACLPolicyBatchGet(ws memdb.WatchSet, ids []string) (uint64, structs.ACLPolicies, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	policies := make(structs.ACLPolicies, 0, len(ids))
	for _, pid := range ids {
		policy, err := getPolicyWithTxn(tx, ws, pid, lookupByID, nil)
		if err != nil {
			return 0, nil, err
		}
		if policy != nil {
			policies = append(policies, policy)
		}
	}
	return maxIndexTxn(tx, tableACLPolicies), policies, nil
}

// getPolicyWithTxn gives the policy with the ID or the name, or nil.
func getPolicyWithTxn(tx ReadTxn, ws memdb.WatchSet, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (*structs.ACLPolicy, error) {
	watchCh, policy, err := aclPolicyLookupTxn(tx, value, by, entMeta)
	if err != nil {
		return nil, fmt.Errorf("failed acl policy lookup: %w", err)
	}
	ws.Add(watchCh)

	if policy == nil {
		return nil, nil
	}
	return asType[*structs.ACLPolicy](policy), nil
}

// aclPolicyGet gives the policy with the ID or the name, and the index.
func (s *Store) aclPolicyGet(ws memdb.WatchSet, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLPolicy, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	policy, err := getPolicyWithTxn(tx, ws, value, by, entMeta)
	if err != nil {
		return 0, nil, err
	}
	return aclPolicyMaxIndex(tx, policy, entMeta), policy, nil
}

// ACLPolicyList gives all the policies.
func (s *Store) ACLPolicyList(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, structs.ACLPolicies, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	iter, err := tx.Get(tableACLPolicies, indexName+"_prefix", entMeta)
	iter, err = aclListInNamespace(iter, err, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl policy lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result structs.ACLPolicies
	for policy := iter.Next(); policy != nil; policy = iter.Next() {
		result = append(result, asType[*structs.ACLPolicy](policy))
	}
	return aclPolicyMaxIndex(tx, nil, entMeta), result, nil
}

// ACLPolicyDeleteByID deletes the policy with the ID.
func (s *Store) ACLPolicyDeleteByID(idx uint64, id string, entMeta *acl.EnterpriseMeta) error {
	return s.aclPolicyDelete(idx, id, lookupByID, entMeta)
}

// ACLPolicyDeleteByName deletes the policy with the name.
func (s *Store) ACLPolicyDeleteByName(idx uint64, name string, entMeta *acl.EnterpriseMeta) error {
	return s.aclPolicyDelete(idx, name, lookupByName, entMeta)
}

// ACLPolicyBatchDelete deletes the policies with the IDs in one
// transaction.
func (s *Store) ACLPolicyBatchDelete(idx uint64, policyIDs []string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, policyID := range policyIDs {
		if err := aclPolicyDeleteTxn(tx, idx, policyID, lookupByID, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aclPolicyDelete deletes the policy with the ID or the name.
func (s *Store) aclPolicyDelete(idx uint64, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclPolicyDeleteTxn(tx, idx, value, by, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// aclPolicyDeleteTxn does the work of aclPolicyDelete in tx. It does not
// delete a builtin policy.
func aclPolicyDeleteTxn(tx WriteTxn, idx uint64, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) error {
	_, rawPolicy, err := aclPolicyLookupTxn(tx, value, by, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl policy lookup: %w", err)
	}
	if rawPolicy == nil {
		return nil
	}

	policy := asType[*structs.ACLPolicy](rawPolicy)
	if builtinPolicy, ok := structs.ACLBuiltinPolicies[policy.ID]; ok {
		return fmt.Errorf("deletion of the builtin %s policy is not permitted", builtinPolicy.Name)
	}
	return aclPolicyDeleteWithPolicy(tx, policy, idx)
}

// ACLRoleBatchSet writes the roles in one transaction.
func (s *Store) ACLRoleBatchSet(idx uint64, roles structs.ACLRoles, allowMissingPolicyIDs bool) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, role := range roles {
		if err := aclRoleSetTxn(tx, idx, role, allowMissingPolicyIDs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ACLRoleSet writes one role.
func (s *Store) ACLRoleSet(idx uint64, role *structs.ACLRole) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclRoleSetTxn(tx, idx, role, false); err != nil {
		return err
	}
	return tx.Commit()
}

// aclRoleSetTxn writes a role in tx and sets its indexes. The name must be
// free or belong to the same role.
func aclRoleSetTxn(tx WriteTxn, idx uint64, role *structs.ACLRole, allowMissing bool) error {
	if role.ID == "" {
		return ErrMissingACLRoleID
	}
	if role.Name == "" {
		return ErrMissingACLRoleName
	}

	_, existingRaw, err := aclRoleGetByID(tx, role.ID, nil)
	if err != nil {
		return fmt.Errorf("failed acl role lookup: %w", err)
	}
	var existing *structs.ACLRole
	if existingRaw != nil {
		existing = asType[*structs.ACLRole](existingRaw)
	}

	q := Query{EnterpriseMeta: role.EnterpriseMeta, Value: role.Name}
	nameMatch, err := tx.First(tableACLRoles, indexName, q)
	if err != nil {
		return fmt.Errorf("failed acl role lookup: %w", err)
	}
	if nameMatch != nil && role.ID != asType[*structs.ACLRole](nameMatch).ID {
		return fmt.Errorf("a role with name %q already exists", role.Name)
	}

	if _, linkErr := resolveLinks(tx, role.Policies, linkPolicy, "role", allowMissing, &role.EnterpriseMeta); linkErr != nil {
		return linkErr
	}
	if idErr := checkIdentities("role", role.ServiceIdentities, role.NodeIdentities, role.TemplatedPolicies); idErr != nil {
		return idErr
	}
	if entErr := aclRoleUpsertValidateEnterprise(tx, role, existing); entErr != nil {
		return entErr
	}

	role.CreateIndex = idx
	if existing != nil {
		role.CreateIndex = existing.CreateIndex
	}
	role.ModifyIndex = idx
	return aclRoleInsert(tx, role)
}

// ACLRoleGetByID gives the role with the ID.
func (s *Store) ACLRoleGetByID(ws memdb.WatchSet, id string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLRole, error) {
	return s.aclRoleGet(ws, id, lookupByID, entMeta)
}

// ACLRoleGetByName gives the role with the name.
func (s *Store) ACLRoleGetByName(ws memdb.WatchSet, name string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLRole, error) {
	return s.aclRoleGet(ws, name, lookupByName, entMeta)
}

// aclRoleGetByName gives the role with the name. A nil entMeta is the
// default namespace of the default partition.
func aclRoleGetByName(tx ReadTxn, name string, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{EnterpriseMeta: *entMeta, Value: name}
	return tx.FirstWatch(tableACLRoles, indexName, q)
}

// aclRoleLookupTxn gives the role with the ID or the name.
func aclRoleLookupTxn(tx ReadTxn, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (watchCh <-chan struct{}, raw interface{}, err error) {
	if by == lookupByName {
		return aclRoleGetByName(tx, value, entMeta)
	}
	return aclRoleGetByID(tx, value, entMeta)
}

// ACLRoleBatchGet gives the roles with the IDs. When a role does not exist,
// there is no error.
func (s *Store) ACLRoleBatchGet(ws memdb.WatchSet, ids []string) (uint64, structs.ACLRoles, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	roles := make(structs.ACLRoles, 0, len(ids))
	for _, rid := range ids {
		role, err := getRoleWithTxn(tx, ws, rid, lookupByID, nil)
		if err != nil {
			return 0, nil, err
		}
		if role != nil {
			roles = append(roles, role)
		}
	}
	return maxIndexTxn(tx, tableACLRoles), roles, nil
}

// getRoleWithTxn gives the role with the ID or the name, with the current
// names of its policies, or nil.
func getRoleWithTxn(tx ReadTxn, ws memdb.WatchSet, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (*structs.ACLRole, error) {
	watchCh, rawRole, err := aclRoleLookupTxn(tx, value, by, entMeta)
	if err != nil {
		return nil, fmt.Errorf("failed acl role lookup: %w", err)
	}
	ws.Add(watchCh)

	if rawRole == nil {
		return nil, nil
	}
	return fixupRolePolicyLinks(tx, asType[*structs.ACLRole](rawRole))
}

// aclRoleGet gives the role with the ID or the name, and the index.
func (s *Store) aclRoleGet(ws memdb.WatchSet, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLRole, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	role, err := getRoleWithTxn(tx, ws, value, by, entMeta)
	if err != nil {
		return 0, nil, err
	}
	return aclRoleMaxIndex(tx, role, entMeta), role, nil
}

// ACLRoleList gives the roles that link to the policy. An empty policy gives
// all the roles.
func (s *Store) ACLRoleList(ws memdb.WatchSet, policy string, entMeta *acl.EnterpriseMeta) (uint64, structs.ACLRoles, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	var iter memdb.ResultIterator
	var err error
	if policy != "" {
		q := Query{Value: policy, EnterpriseMeta: *entMeta}
		iter, err = tx.Get(tableACLRoles, indexPolicies, q)
	} else {
		iter, err = tx.Get(tableACLRoles, indexName+"_prefix", entMeta)
	}
	iter, err = aclListInNamespace(iter, err, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl role lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result structs.ACLRoles
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		role, fixErr := fixupRolePolicyLinks(tx, asType[*structs.ACLRole](raw))
		if fixErr != nil {
			return 0, nil, fixErr
		}
		result = append(result, role)
	}
	return aclRoleMaxIndex(tx, nil, entMeta), result, nil
}

// ACLRoleDeleteByID deletes the role with the ID.
func (s *Store) ACLRoleDeleteByID(idx uint64, id string, entMeta *acl.EnterpriseMeta) error {
	return s.aclRoleDelete(idx, id, lookupByID, entMeta)
}

// ACLRoleDeleteByName deletes the role with the name.
func (s *Store) ACLRoleDeleteByName(idx uint64, name string, entMeta *acl.EnterpriseMeta) error {
	return s.aclRoleDelete(idx, name, lookupByName, entMeta)
}

// ACLRoleBatchDelete deletes the roles with the IDs in one transaction.
func (s *Store) ACLRoleBatchDelete(idx uint64, roleIDs []string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, roleID := range roleIDs {
		if err := aclRoleDeleteTxn(tx, idx, roleID, lookupByID, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aclRoleDelete deletes the role with the ID or the name.
func (s *Store) aclRoleDelete(idx uint64, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclRoleDeleteTxn(tx, idx, value, by, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// aclRoleDeleteTxn does the work of aclRoleDelete in tx.
func aclRoleDeleteTxn(tx WriteTxn, idx uint64, value string, by aclLookupBy, entMeta *acl.EnterpriseMeta) error {
	_, rawRole, err := aclRoleLookupTxn(tx, value, by, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl role lookup: %w", err)
	}
	if rawRole == nil {
		return nil
	}
	return aclRoleDeleteWithRole(tx, asType[*structs.ACLRole](rawRole), idx)
}

// ACLBindingRuleBatchSet writes the binding rules in one transaction.
func (s *Store) ACLBindingRuleBatchSet(idx uint64, rules structs.ACLBindingRules) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, rule := range rules {
		if err := aclBindingRuleSetTxn(tx, idx, rule); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ACLBindingRuleSet writes one binding rule.
func (s *Store) ACLBindingRuleSet(idx uint64, rule *structs.ACLBindingRule) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclBindingRuleSetTxn(tx, idx, rule); err != nil {
		return err
	}
	return tx.Commit()
}

// aclBindingRuleSetTxn writes a binding rule in tx and sets its indexes.
// The auth method of the rule must exist.
func aclBindingRuleSetTxn(tx WriteTxn, idx uint64, rule *structs.ACLBindingRule) error {
	if rule.ID == "" {
		return ErrMissingACLBindingRuleID
	}
	if rule.AuthMethod == "" {
		return ErrMissingACLBindingRuleAuthMethod
	}

	_, existingRaw, err := aclBindingRuleGetByID(tx, rule.ID, nil)
	if err != nil {
		return fmt.Errorf("failed acl binding rule lookup: %w", err)
	}
	var existing *structs.ACLBindingRule
	rule.CreateIndex = idx
	if existingRaw != nil {
		existing = asType[*structs.ACLBindingRule](existingRaw)
		rule.CreateIndex = existing.CreateIndex
	}
	rule.ModifyIndex = idx

	if entErr := aclBindingRuleUpsertValidateEnterprise(tx, rule, existing); entErr != nil {
		return entErr
	}

	_, method, err := aclAuthMethodGetByName(tx, rule.AuthMethod, &rule.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed acl auth method lookup: %w", err)
	}
	if method == nil {
		return errors.New("failed inserting acl binding rule: auth method not found")
	}
	return aclBindingRuleInsert(tx, rule)
}

// ACLBindingRuleGetByID gives the binding rule with the ID.
func (s *Store) ACLBindingRuleGetByID(ws memdb.WatchSet, id string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLBindingRule, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	watchCh, rawRule, err := aclBindingRuleGetByID(tx, id, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl binding rule lookup: %w", err)
	}
	ws.Add(watchCh)

	var rule *structs.ACLBindingRule
	if rawRule != nil {
		rule = asType[*structs.ACLBindingRule](rawRule)
	}
	return aclBindingRuleMaxIndex(tx, rule, entMeta), rule, nil
}

// ACLBindingRuleList gives the binding rules of the auth method. An empty
// method name gives all the binding rules.
func (s *Store) ACLBindingRuleList(ws memdb.WatchSet, methodName string, entMeta *acl.EnterpriseMeta) (uint64, structs.ACLBindingRules, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	var (
		iter memdb.ResultIterator
		err  error
	)
	if methodName != "" {
		iter, err = aclBindingRuleListByAuthMethod(tx, methodName, entMeta)
	} else {
		iter, err = aclBindingRuleList(tx, entMeta)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl binding rule lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result structs.ACLBindingRules
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		result = append(result, asType[*structs.ACLBindingRule](raw))
	}
	return aclBindingRuleMaxIndex(tx, nil, entMeta), result, nil
}

// ACLBindingRuleDeleteByID deletes the binding rule with the ID.
func (s *Store) ACLBindingRuleDeleteByID(idx uint64, id string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclBindingRuleDeleteTxn(tx, idx, id, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// ACLBindingRuleBatchDelete deletes the binding rules with the IDs in one
// transaction.
func (s *Store) ACLBindingRuleBatchDelete(idx uint64, bindingRuleIDs []string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, bindingRuleID := range bindingRuleIDs {
		if err := aclBindingRuleDeleteTxn(tx, idx, bindingRuleID, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aclBindingRuleDeleteTxn deletes the binding rule with the ID in tx.
func aclBindingRuleDeleteTxn(tx WriteTxn, idx uint64, id string, entMeta *acl.EnterpriseMeta) error {
	_, rawRule, err := aclBindingRuleGetByID(tx, id, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl binding rule lookup: %w", err)
	}
	if rawRule == nil {
		return nil
	}

	if deleteErr := aclBindingRuleDeleteWithRule(tx, asType[*structs.ACLBindingRule](rawRule), idx); deleteErr != nil {
		return fmt.Errorf("failed deleting acl binding rule: %w", deleteErr)
	}
	return nil
}

// aclBindingRuleDeleteAllForAuthMethodTxn deletes the binding rules of the
// auth method.
func aclBindingRuleDeleteAllForAuthMethodTxn(tx WriteTxn, idx uint64, methodName string, entMeta *acl.EnterpriseMeta) error {
	iter, err := aclBindingRuleListByAuthMethod(tx, methodName, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl binding rule lookup: %w", err)
	}

	// Collect first, because a delete changes the table of the iterator.
	var rules structs.ACLBindingRules
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		rules = append(rules, asType[*structs.ACLBindingRule](raw))
	}
	for _, rule := range rules {
		if deleteErr := aclBindingRuleDeleteWithRule(tx, rule, idx); deleteErr != nil {
			return deleteErr
		}
	}
	return nil
}

// ACLAuthMethodBatchSet writes the auth methods in one transaction. Only
// replication uses it, so it writes the methods as they are.
func (s *Store) ACLAuthMethodBatchSet(idx uint64, methods structs.ACLAuthMethods) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, method := range methods {
		if err := aclAuthMethodSetTxn(tx, idx, method); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ACLAuthMethodSet writes one auth method.
func (s *Store) ACLAuthMethodSet(idx uint64, method *structs.ACLAuthMethod) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclAuthMethodSetTxn(tx, idx, method); err != nil {
		return err
	}
	return tx.Commit()
}

// aclAuthMethodSetTxn writes an auth method in tx and sets its indexes.
func aclAuthMethodSetTxn(tx WriteTxn, idx uint64, method *structs.ACLAuthMethod) error {
	if method.Name == "" {
		return ErrMissingACLAuthMethodName
	}
	if method.Type == "" {
		return ErrMissingACLAuthMethodType
	}

	_, existingRaw, err := aclAuthMethodGetByName(tx, method.Name, &method.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed acl auth method lookup: %w", err)
	}
	var existing *structs.ACLAuthMethod
	method.CreateIndex = idx
	if existingRaw != nil {
		existing = asType[*structs.ACLAuthMethod](existingRaw)
		method.CreateIndex = existing.CreateIndex
	}
	method.ModifyIndex = idx

	if entErr := aclAuthMethodUpsertValidateEnterprise(tx, method, existing); entErr != nil {
		return entErr
	}
	return aclAuthMethodInsert(tx, method)
}

// ACLAuthMethodGetByName gives the auth method with the name, and the index.
func (s *Store) ACLAuthMethodGetByName(ws memdb.WatchSet, name string, entMeta *acl.EnterpriseMeta) (uint64, *structs.ACLAuthMethod, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	method, err := getAuthMethodWithTxn(tx, ws, name, entMeta)
	if err != nil {
		return 0, nil, err
	}
	return aclAuthMethodMaxIndex(tx, method, entMeta), method, nil
}

// getAuthMethodWithTxn gives the auth method with the name, or nil.
func getAuthMethodWithTxn(tx ReadTxn, ws memdb.WatchSet, name string, entMeta *acl.EnterpriseMeta) (*structs.ACLAuthMethod, error) {
	watchCh, rawMethod, err := aclAuthMethodGetByName(tx, name, entMeta)
	if err != nil {
		return nil, fmt.Errorf("failed acl auth method lookup: %w", err)
	}
	ws.Add(watchCh)

	if rawMethod == nil {
		return nil, nil
	}
	return asType[*structs.ACLAuthMethod](rawMethod), nil
}

// ACLAuthMethodList gives all the auth methods.
func (s *Store) ACLAuthMethodList(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, structs.ACLAuthMethods, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	iter, err := aclAuthMethodList(tx, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed acl auth method lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var result structs.ACLAuthMethods
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		result = append(result, asType[*structs.ACLAuthMethod](raw))
	}
	return aclAuthMethodMaxIndex(tx, nil, entMeta), result, nil
}

// ACLAuthMethodDeleteByName deletes the auth method with the name, with its
// binding rules and tokens.
func (s *Store) ACLAuthMethodDeleteByName(idx uint64, name string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := aclAuthMethodDeleteTxn(tx, idx, name, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// ACLAuthMethodBatchDelete deletes the auth methods with the names in one
// transaction. All the methods use the same entMeta. That is correct
// because replication does not copy auth methods, so no batch has methods
// of different namespaces.
func (s *Store) ACLAuthMethodBatchDelete(idx uint64, names []string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, name := range names {
		if err := aclAuthMethodDeleteTxn(tx, idx, name, entMeta); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// aclAuthMethodDeleteTxn deletes the auth method with the name in tx, with
// its binding rules and the tokens with its locality.
func aclAuthMethodDeleteTxn(tx WriteTxn, idx uint64, name string, entMeta *acl.EnterpriseMeta) error {
	_, rawMethod, err := aclAuthMethodGetByName(tx, name, entMeta)
	if err != nil {
		return fmt.Errorf("failed acl auth method lookup: %w", err)
	}
	if rawMethod == nil {
		return nil
	}

	method := asType[*structs.ACLAuthMethod](rawMethod)
	if ruleErr := aclBindingRuleDeleteAllForAuthMethodTxn(tx, idx, method.Name, entMeta); ruleErr != nil {
		return ruleErr
	}
	if localityErr := aclTokenDeleteAllForAuthMethodTxn(tx, idx, method.Name, method.TokenLocality == "global", entMeta); localityErr != nil {
		return localityErr
	}
	return aclAuthMethodDeleteWithMethod(tx, method, idx)
}

// aclTokenList gives the local or the global tokens. The locality index
// also handles the wildcard namespace.
func aclTokenList(tx ReadTxn, entMeta *acl.EnterpriseMeta, locality bool) (memdb.ResultIterator, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := BoolQuery{
		Value:          locality,
		EnterpriseMeta: *entMeta,
	}
	return tx.Get(tableACLTokens, indexLocality, q)
}

// intFromBool gives 1 for true and 0 for false.
func intFromBool(cond bool) byte {
	if cond {
		return 1
	}
	return 0
}

// aclPolicyInsert writes the policy and sets the policies index.
func aclPolicyInsert(tx WriteTxn, policy *structs.ACLPolicy) error {
	if err := tx.Insert(tableACLPolicies, policy); err != nil {
		return fmt.Errorf("failed inserting acl policy: %w", err)
	}
	return updateTableIndexEntries(tx, tableACLPolicies, policy.ModifyIndex, &policy.EnterpriseMeta)
}

// aclRoleInsert writes the role and sets the roles index.
func aclRoleInsert(tx WriteTxn, role *structs.ACLRole) error {
	if err := tx.Insert(tableACLRoles, role); err != nil {
		return fmt.Errorf("failed inserting acl role: %w", err)
	}
	return updateTableIndexEntries(tx, tableACLRoles, role.ModifyIndex, &role.EnterpriseMeta)
}

// aclTokenInsert writes the token and sets the tokens index.
func aclTokenInsert(tx WriteTxn, token *structs.ACLToken) error {
	if err := tx.Insert(tableACLTokens, token); err != nil {
		return fmt.Errorf("failed inserting acl token: %w", err)
	}
	return updateTableIndexEntries(tx, tableACLTokens, token.ModifyIndex, token.EnterpriseMetadata())
}

// aclAuthMethodInsert writes the auth method and sets the auth methods
// index.
func aclAuthMethodInsert(tx WriteTxn, method *structs.ACLAuthMethod) error {
	if err := tx.Insert(tableACLAuthMethods, method); err != nil {
		return fmt.Errorf("failed inserting acl auth method: %w", err)
	}
	return updateTableIndexEntries(tx, tableACLAuthMethods, method.ModifyIndex, &method.EnterpriseMeta)
}

// aclBindingRuleInsert writes the binding rule and sets the binding rules
// index.
func aclBindingRuleInsert(tx WriteTxn, rule *structs.ACLBindingRule) error {
	rule.Normalize()

	if err := tx.Insert(tableACLBindingRules, rule); err != nil {
		return fmt.Errorf("failed inserting acl binding rule: %w", err)
	}
	return updateTableIndexEntries(tx, tableACLBindingRules, rule.ModifyIndex, &rule.EnterpriseMeta)
}
