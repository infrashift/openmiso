// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"github.com/armon/go-radix"

	"github.com/infrashift/openmiso/lib/assert"
)

type policyAuthorizer struct {
	// aclRule contains the acl management policy.
	aclRule *policyAuthorizerRule

	// agentRules contain the exact-match agent policies
	agentRules *radix.Tree

	// intentionRules contains the service intention exact-match policies
	intentionRules *radix.Tree

	// keyRules contains the key exact-match policies
	keyRules *radix.Tree

	// nodeRules contains the node exact-match policies
	nodeRules *radix.Tree

	// serviceRules contains the service exact-match policies
	serviceRules *radix.Tree

	// sessionRules contains the session exact-match policies
	sessionRules *radix.Tree

	// eventRules contains the user event exact-match policies
	eventRules *radix.Tree

	// preparedQueryRules contains the prepared query exact-match policies
	preparedQueryRules *radix.Tree

	// keyringRule contains the keyring policy. The keyring has one rule
	// and no prefixes, so it has no radix tree.
	keyringRule *policyAuthorizerRule

	// operatorRule contains the operator policies.
	operatorRule *policyAuthorizerRule

	// meshRule contains the mesh policies.
	meshRule *policyAuthorizerRule

	// peeringRule contains the peering policies.
	peeringRule *policyAuthorizerRule

	// embedded enterprise policy authorizer
	enterprisePolicyAuthorizer
}

// policyAuthorizerRule holds the access level of one rule and the
// enterprise part of the rule.
type policyAuthorizerRule struct {
	// access is the access level of the rule.
	access AccessLevel

	EnterpriseRule
}

// policyAuthorizerRadixLeaf is the value of each node in the radix trees of
// the policy authorizer. It holds the exact rule and the prefix rule for one
// segment.
type policyAuthorizerRadixLeaf struct {
	exact  *policyAuthorizerRule
	prefix *policyAuthorizerRule
}

// radixLeaf gives the leaf of a radix tree of the policy authorizer. Only
// insertPolicyIntoRadix puts values into these trees.
func radixLeaf(raw interface{}) *policyAuthorizerRadixLeaf {
	leaf, ok := raw.(*policyAuthorizerRadixLeaf)
	assert.That(ok, "a policy radix tree holds only policy leaves")
	return leaf
}

// getPolicy gives the exact rule for the segment. When the tree has no exact
// rule for the segment, it gives the longest prefix rule.
func getPolicy(segment string, tree *radix.Tree) (policy *policyAuthorizerRule, found bool) {
	found = false

	tree.WalkPath(segment, func(path string, leaf interface{}) bool {
		policies := radixLeaf(leaf)
		if policies.exact != nil && path == segment {
			found = true
			policy = policies.exact
			return true
		}

		if policies.prefix != nil {
			found = true
			policy = policies.prefix
		}
		return false
	})
	return
}

// insertPolicyIntoRadix sets the exact rule or the prefix rule of the leaf
// for the segment. When prefix is true, it sets the prefix rule. It keeps
// the other rule of the leaf.
func insertPolicyIntoRadix(segment, policy string, ent *EnterpriseRule, tree *radix.Tree, prefix bool) error {
	al, err := AccessLevelFromString(policy)
	if err != nil {
		return err
	}
	policyRule := policyAuthorizerRule{
		access: al,
	}

	if ent != nil {
		policyRule.EnterpriseRule = *ent
	}

	var policyLeaf *policyAuthorizerRadixLeaf
	leaf, found := tree.Get(segment)
	if found {
		policyLeaf = radixLeaf(leaf)
	} else {
		policyLeaf = &policyAuthorizerRadixLeaf{}
		tree.Insert(segment, policyLeaf)
	}

	if prefix {
		policyLeaf.prefix = &policyRule
	} else {
		policyLeaf.exact = &policyRule
	}

	return nil
}

// enforce gives the decision of an access level for a required access.
func enforce(rule, requiredPermission AccessLevel) EnforcementDecision {
	switch rule {
	case AccessWrite:
		// gives read, list and write
		return Allow
	case AccessList:
		// gives read and list
		if requiredPermission == AccessList || requiredPermission == AccessRead {
			return Allow
		} else {
			return Deny
		}
	case AccessRead:
		// gives only read
		if requiredPermission == AccessRead {
			return Allow
		} else {
			return Deny
		}
	case AccessDeny:
		// explicit denial - do not recurse
		return Deny
	default:
		// need to recurse as there was no specific access level set
		return Default
	}
}

func defaultIsAllow(decision EnforcementDecision) EnforcementDecision {
	switch decision {
	case Allow, Default:
		return Allow
	default:
		return Deny
	}
}

// radixRule is one rule for a radix tree of the policy authorizer.
type radixRule struct {
	segment string
	policy  string
	ent     *EnterpriseRule
	tree    *radix.Tree
	prefix  bool
}

// loadRules puts the rules of the policy into the authorizer. The
// authorizer must be new.
func (p *policyAuthorizer) loadRules(policy *PolicyRules) error {
	assert.That(policy != nil, "loadRules needs the policy rules")
	rules := p.agentKeyNodeRules(policy)
	rules = append(rules, p.serviceAndIntentionRules(policy)...)
	rules = append(rules, p.sessionEventQueryRules(policy)...)
	for _, r := range rules {
		if err := insertPolicyIntoRadix(r.segment, r.policy, r.ent, r.tree, r.prefix); err != nil {
			return err
		}
	}
	return p.loadSingleRules(policy)
}

func (p *policyAuthorizer) agentKeyNodeRules(policy *PolicyRules) []radixRule {
	out := make([]radixRule, 0, len(policy.Agents)+len(policy.AgentPrefixes)+
		len(policy.Keys)+len(policy.KeyPrefixes)+len(policy.Nodes)+len(policy.NodePrefixes))
	for _, r := range policy.Agents {
		out = append(out, radixRule{r.Node, r.Policy, nil, p.agentRules, false})
	}
	for _, r := range policy.AgentPrefixes {
		out = append(out, radixRule{r.Node, r.Policy, nil, p.agentRules, true})
	}
	for _, r := range policy.Keys {
		out = append(out, radixRule{r.Prefix, r.Policy, &r.EnterpriseRule, p.keyRules, false})
	}
	for _, r := range policy.KeyPrefixes {
		out = append(out, radixRule{r.Prefix, r.Policy, &r.EnterpriseRule, p.keyRules, true})
	}
	for _, r := range policy.Nodes {
		out = append(out, radixRule{r.Name, r.Policy, &r.EnterpriseRule, p.nodeRules, false})
	}
	for _, r := range policy.NodePrefixes {
		out = append(out, radixRule{r.Name, r.Policy, &r.EnterpriseRule, p.nodeRules, true})
	}
	return out
}

// serviceAndIntentionRules gives the service rules and the intention rules.
// A service rule without an intentions policy gives read on the intentions
// when the service policy gives read or write. Else it gives deny.
func (p *policyAuthorizer) serviceAndIntentionRules(policy *PolicyRules) []radixRule {
	out := make([]radixRule, 0, 2*(len(policy.Services)+len(policy.ServicePrefixes)))
	for _, r := range policy.Services {
		out = append(out,
			radixRule{r.Name, r.Policy, &r.EnterpriseRule, p.serviceRules, false},
			radixRule{r.Name, intentionPolicy(r), &r.EnterpriseRule, p.intentionRules, false})
	}
	for _, r := range policy.ServicePrefixes {
		out = append(out,
			radixRule{r.Name, r.Policy, &r.EnterpriseRule, p.serviceRules, true},
			radixRule{r.Name, intentionPolicy(r), &r.EnterpriseRule, p.intentionRules, true})
	}
	return out
}

func intentionPolicy(r *ServiceRule) string {
	if r.Intentions != "" {
		return r.Intentions
	}
	if r.Policy == PolicyRead || r.Policy == PolicyWrite {
		return PolicyRead
	}
	return PolicyDeny
}

func (p *policyAuthorizer) sessionEventQueryRules(policy *PolicyRules) []radixRule {
	out := make([]radixRule, 0, len(policy.Sessions)+len(policy.SessionPrefixes)+
		len(policy.Events)+len(policy.EventPrefixes)+len(policy.PreparedQueries)+len(policy.PreparedQueryPrefixes))
	for _, r := range policy.Sessions {
		out = append(out, radixRule{r.Node, r.Policy, nil, p.sessionRules, false})
	}
	for _, r := range policy.SessionPrefixes {
		out = append(out, radixRule{r.Node, r.Policy, nil, p.sessionRules, true})
	}
	for _, r := range policy.Events {
		out = append(out, radixRule{r.Event, r.Policy, nil, p.eventRules, false})
	}
	for _, r := range policy.EventPrefixes {
		out = append(out, radixRule{r.Event, r.Policy, nil, p.eventRules, true})
	}
	for _, r := range policy.PreparedQueries {
		out = append(out, radixRule{r.Prefix, r.Policy, nil, p.preparedQueryRules, false})
	}
	for _, r := range policy.PreparedQueryPrefixes {
		out = append(out, radixRule{r.Prefix, r.Policy, nil, p.preparedQueryRules, true})
	}
	return out
}

// loadSingleRules loads the rules that have one level for all resources.
func (p *policyAuthorizer) loadSingleRules(policy *PolicyRules) error {
	var err error
	if p.aclRule, err = singleRule(policy.ACL); err != nil {
		return err
	}
	if p.keyringRule, err = singleRule(policy.Keyring); err != nil {
		return err
	}
	if p.operatorRule, err = singleRule(policy.Operator); err != nil {
		return err
	}
	if p.meshRule, err = singleRule(policy.Mesh); err != nil {
		return err
	}
	p.peeringRule, err = singleRule(policy.Peering)
	return err
}

// singleRule gives nil for an empty policy.
func singleRule(policy string) (*policyAuthorizerRule, error) {
	if policy == "" {
		return nil, nil
	}
	access, err := AccessLevelFromString(policy)
	if err != nil {
		return nil, err
	}
	return &policyAuthorizerRule{access: access}, nil
}

func newPolicyAuthorizer(policies []*Policy, ent *Config) (*policyAuthorizer, error) {
	policy := MergePolicies(policies)

	return newPolicyAuthorizerFromRules(&policy.PolicyRules, ent)
}

func newPolicyAuthorizerFromRules(rules *PolicyRules, ent *Config) (*policyAuthorizer, error) {
	p := &policyAuthorizer{
		agentRules:         radix.New(),
		intentionRules:     radix.New(),
		keyRules:           radix.New(),
		nodeRules:          radix.New(),
		serviceRules:       radix.New(),
		sessionRules:       radix.New(),
		eventRules:         radix.New(),
		preparedQueryRules: radix.New(),
	}

	p.init(ent)

	if err := p.loadRules(rules); err != nil {
		return nil, err
	}

	return p, nil
}

// enforceCallback gives the decision of one leaf of a radix tree for
// anyAllowed and allAllowed. The raw argument is the value of the leaf. When
// prefixOnly is true, the callback uses only the prefix rule of the leaf.
//
// semscope: allow(NASA-P10-09) each caller gives a function literal, so a reader and a tool can follow it.
type enforceCallback func(raw interface{}, prefixOnly bool) EnforcementDecision

func anyAllowed(tree *radix.Tree, enforceFn enforceCallback) EnforcementDecision {
	decision := Default

	// The empty prefix rule applies to all segments. When it gives Deny, the
	// result is Deny, but a more specific rule can still give Allow.
	if raw, found := tree.Get(""); found {
		decision = enforceFn(raw, true)
		if decision == Allow {
			return Allow
		}
	}

	tree.Walk(func(_ string, raw interface{}) bool {
		if enforceFn(raw, false) == Allow {
			decision = Allow
			return true
		}

		return false
	})

	return decision
}

func allAllowed(tree *radix.Tree, enforceFn enforceCallback) EnforcementDecision {
	decision := Default

	// The empty prefix rule applies to all segments. When it gives Allow,
	// each other rule must also give Allow. When it gives Deny, the result is
	// Deny.
	if raw, found := tree.Get(""); found {
		decision = enforceFn(raw, true)
		if decision == Deny {
			return Deny
		}
	}

	tree.Walk(func(_ string, raw interface{}) bool {
		if enforceFn(raw, false) == Deny {
			decision = Deny
			return true
		}
		return false
	})

	return decision
}

func (authz *policyAuthorizer) anyAllowed(tree *radix.Tree, requiredPermission AccessLevel) EnforcementDecision {
	return anyAllowed(tree, func(raw interface{}, prefixOnly bool) EnforcementDecision {
		leaf := radixLeaf(raw)
		decision := Default

		if leaf.prefix != nil {
			decision = enforce(leaf.prefix.access, requiredPermission)
		}

		if prefixOnly || decision == Allow || leaf.exact == nil {
			return decision
		}

		return enforce(leaf.exact.access, requiredPermission)
	})
}

func (authz *policyAuthorizer) allAllowed(tree *radix.Tree, requiredPermission AccessLevel) EnforcementDecision {
	return allAllowed(tree, func(raw interface{}, prefixOnly bool) EnforcementDecision {
		leaf := radixLeaf(raw)
		prefixDecision := Default

		if leaf.prefix != nil {
			prefixDecision = enforce(leaf.prefix.access, requiredPermission)
		}

		if prefixOnly || prefixDecision == Deny || leaf.exact == nil {
			return prefixDecision
		}

		decision := enforce(leaf.exact.access, requiredPermission)

		if decision == Default {
			// basically this means defer to the prefix decision as the
			// authorizer rule made no decision with an exact match rule
			return prefixDecision
		}

		return decision
	})
}

// ACLRead gives the decision to read the ACL objects.
func (p *policyAuthorizer) ACLRead(*AuthorizerContext) EnforcementDecision {
	if p.aclRule != nil {
		return enforce(p.aclRule.access, AccessRead)
	}
	return Default
}

// ACLWrite gives the decision to change the ACL objects.
func (p *policyAuthorizer) ACLWrite(*AuthorizerContext) EnforcementDecision {
	if p.aclRule != nil {
		return enforce(p.aclRule.access, AccessWrite)
	}
	return Default
}

// AgentRead gives the decision to read the agent endpoints of a node.
func (p *policyAuthorizer) AgentRead(node string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(node, p.agentRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// AgentWrite gives the decision to change a node through the agent endpoints.
func (p *policyAuthorizer) AgentWrite(node string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(node, p.agentRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// Snapshot gives the decision to save and restore snapshots.
func (p *policyAuthorizer) Snapshot(_ *AuthorizerContext) EnforcementDecision {
	if p.aclRule != nil {
		return enforce(p.aclRule.access, AccessWrite)
	}
	return Default
}

// EventRead gives the decision to read a user event.
func (p *policyAuthorizer) EventRead(name string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(name, p.eventRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// EventWrite gives the decision to send a user event.
func (p *policyAuthorizer) EventWrite(name string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(name, p.eventRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// IntentionDefaultAllow gives the decision to allow a mesh connection that no
// intention matches.
func (p *policyAuthorizer) IntentionDefaultAllow(_ *AuthorizerContext) EnforcementDecision {
	// A policy has no rule for this decision. The next authorizer in the
	// chain makes it.
	return Default
}

// IntentionRead gives the decision to read an intention.
func (p *policyAuthorizer) IntentionRead(prefix string, _ *AuthorizerContext) EnforcementDecision {
	if prefix == "*" {
		return p.anyAllowed(p.intentionRules, AccessRead)
	}

	if rule, ok := getPolicy(prefix, p.intentionRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// IntentionWrite gives the decision to create, change or delete an intention.
func (p *policyAuthorizer) IntentionWrite(prefix string, _ *AuthorizerContext) EnforcementDecision {
	if prefix == "*" {
		return p.allAllowed(p.intentionRules, AccessWrite)
	}

	if rule, ok := getPolicy(prefix, p.intentionRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// KeyRead gives the decision to read a key.
func (p *policyAuthorizer) KeyRead(key string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(key, p.keyRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// KeyList gives the decision to list the keys under a prefix.
func (p *policyAuthorizer) KeyList(key string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(key, p.keyRules); ok {
		return enforce(rule.access, AccessList)
	}
	return Default
}

// KeyWrite gives the decision to write a key.
func (p *policyAuthorizer) KeyWrite(key string, entCtx *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(key, p.keyRules); ok {
		decision := enforce(rule.access, AccessWrite)
		if decision == Allow {
			return defaultIsAllow(p.enforce(&rule.EnterpriseRule, entCtx))
		}
		return decision
	}
	return Default
}

// KeyWritePrefix gives the decision to write all the keys under a prefix. A
// rule under the prefix that does not give write denies it.
func (p *policyAuthorizer) KeyWritePrefix(prefix string, _ *AuthorizerContext) EnforcementDecision {
	baseAccess := p.keyPrefixBaseAccess(prefix)
	if baseAccess == Deny || p.keyRuleUnderPrefixDeniesWrite(prefix) {
		return Deny
	}
	return baseAccess
}

// keyPrefixBaseAccess gives the decision of the longest prefix rule that
// applies to the prefix. WalkPath starts at the root and goes down to the
// prefix, so the last prefix rule is the longest.
func (p *policyAuthorizer) keyPrefixBaseAccess(prefix string) EnforcementDecision {
	baseAccess := Default
	p.keyRules.WalkPath(prefix, func(_ string, raw interface{}) bool {
		rule := radixLeaf(raw)
		if rule.prefix != nil {
			baseAccess = Deny
			if rule.prefix.access == AccessWrite {
				baseAccess = Allow
			}
		}
		return false
	})
	return baseAccess
}

// keyRuleUnderPrefixDeniesWrite reports whether a prefix rule or an exact
// rule under the prefix does not give write.
func (p *policyAuthorizer) keyRuleUnderPrefixDeniesWrite(prefix string) bool {
	denied := false
	p.keyRules.WalkPrefix(prefix, func(_ string, raw interface{}) bool {
		rule := radixLeaf(raw)
		denied = (rule.prefix != nil && rule.prefix.access != AccessWrite) ||
			(rule.exact != nil && rule.exact.access != AccessWrite)
		return denied
	})
	return denied
}

// KeyringRead gives the decision to read the gossip keyring.
func (p *policyAuthorizer) KeyringRead(*AuthorizerContext) EnforcementDecision {
	if p.keyringRule != nil {
		return enforce(p.keyringRule.access, AccessRead)
	}
	return Default
}

// KeyringWrite gives the decision to change the gossip keyring.
func (p *policyAuthorizer) KeyringWrite(*AuthorizerContext) EnforcementDecision {
	if p.keyringRule != nil {
		return enforce(p.keyringRule.access, AccessWrite)
	}
	return Default
}

// MeshRead gives the decision to use the mesh functions that read data.
func (p *policyAuthorizer) MeshRead(ctx *AuthorizerContext) EnforcementDecision {
	if p.meshRule != nil {
		return enforce(p.meshRule.access, AccessRead)
	}
	// default to OperatorRead access
	return p.OperatorRead(ctx)
}

// MeshWrite gives the decision to use the mesh functions that change data.
func (p *policyAuthorizer) MeshWrite(ctx *AuthorizerContext) EnforcementDecision {
	if p.meshRule != nil {
		return enforce(p.meshRule.access, AccessWrite)
	}
	// default to OperatorWrite access
	return p.OperatorWrite(ctx)
}

// PeeringRead gives the decision to use the peering functions that read data.
func (p *policyAuthorizer) PeeringRead(ctx *AuthorizerContext) EnforcementDecision {
	if p.peeringRule != nil {
		return enforce(p.peeringRule.access, AccessRead)
	}
	// default to OperatorRead access
	return p.OperatorRead(ctx)
}

// PeeringWrite gives the decision to use the peering functions that change
// data.
func (p *policyAuthorizer) PeeringWrite(ctx *AuthorizerContext) EnforcementDecision {
	if p.peeringRule != nil {
		return enforce(p.peeringRule.access, AccessWrite)
	}
	// default to OperatorWrite access
	return p.OperatorWrite(ctx)
}

// OperatorRead gives the decision to use the operator functions that read
// data.
func (p *policyAuthorizer) OperatorRead(*AuthorizerContext) EnforcementDecision {
	if p.operatorRule != nil {
		return enforce(p.operatorRule.access, AccessRead)
	}
	return Default
}

// OperatorWrite gives the decision to use the operator functions that change
// data.
func (p *policyAuthorizer) OperatorWrite(*AuthorizerContext) EnforcementDecision {
	if p.operatorRule != nil {
		return enforce(p.operatorRule.access, AccessWrite)
	}
	return Default
}

// NodeRead gives the decision to read (discover) a node.
func (p *policyAuthorizer) NodeRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	// A node that a peer exports is readable when one of these is true:
	//  - The request comes from a local service. That service has
	//    service:write on a name.
	//  - The token can read all the local nodes, so it can also read the
	//    nodes that peers export.
	if ctx.PeerOrEmpty() != "" {
		if p.ServiceWriteAny(nil) == Allow {
			return Allow
		}
		return p.NodeReadAll(nil)
	}
	if rule, ok := getPolicy(name, p.nodeRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// NodeReadAll gives the decision to read (discover) all the nodes.
func (p *policyAuthorizer) NodeReadAll(_ *AuthorizerContext) EnforcementDecision {
	return p.allAllowed(p.nodeRules, AccessRead)
}

// NodeWrite gives the decision to register or change a node.
func (p *policyAuthorizer) NodeWrite(name string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(name, p.nodeRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// PreparedQueryRead gives the decision to read the contents of a prepared
// query. It does not control who can run the query.
func (p *policyAuthorizer) PreparedQueryRead(prefix string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(prefix, p.preparedQueryRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// PreparedQueryWrite gives the decision to create, change or delete a
// prepared query.
func (p *policyAuthorizer) PreparedQueryWrite(prefix string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(prefix, p.preparedQueryRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// ServiceRead gives the decision to read a service.
func (p *policyAuthorizer) ServiceRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	// A service that a peer exports is readable when one of these is true:
	//  - The request comes from a local service. That service has
	//    service:write on a name.
	//  - The token can read all the local services, so it can also read the
	//    services that peers export.
	if ctx.PeerOrEmpty() != "" {
		if p.ServiceWriteAny(nil) == Allow {
			return Allow
		}
		return p.ServiceReadAll(nil)
	}
	if rule, ok := getPolicy(name, p.serviceRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// ServiceReadAll gives the decision to read all the services.
func (p *policyAuthorizer) ServiceReadAll(_ *AuthorizerContext) EnforcementDecision {
	return p.allAllowed(p.serviceRules, AccessRead)
}

// ServiceWrite gives the decision to register or change a service.
func (p *policyAuthorizer) ServiceWrite(name string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(name, p.serviceRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// ServiceWriteAny gives the decision to write at least one service.
func (p *policyAuthorizer) ServiceWriteAny(_ *AuthorizerContext) EnforcementDecision {
	return p.anyAllowed(p.serviceRules, AccessWrite)
}

// SessionRead gives the decision to read the sessions of a node.
func (p *policyAuthorizer) SessionRead(node string, _ *AuthorizerContext) EnforcementDecision {
	if rule, ok := getPolicy(node, p.sessionRules); ok {
		return enforce(rule.access, AccessRead)
	}
	return Default
}

// SessionWrite gives the decision to create a session for a node.
func (p *policyAuthorizer) SessionWrite(node string, _ *AuthorizerContext) EnforcementDecision {
	// Check for an exact rule or catch-all
	if rule, ok := getPolicy(node, p.sessionRules); ok {
		return enforce(rule.access, AccessWrite)
	}
	return Default
}

// ToAllowAuthorizer gives an AllowAuthorizer that wraps the authorizer.
func (p *policyAuthorizer) ToAllowAuthorizer() AllowAuthorizer {
	return AllowAuthorizer{Authorizer: p}
}
