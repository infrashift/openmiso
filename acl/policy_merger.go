// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import "github.com/infrashift/openmiso/lib/assert"

type policyRulesMergeContext struct {
	aclRule                  string
	agentRules               map[string]*AgentRule
	agentPrefixRules         map[string]*AgentRule
	eventRules               map[string]*EventRule
	eventPrefixRules         map[string]*EventRule
	keyringRule              string
	keyRules                 map[string]*KeyRule
	keyPrefixRules           map[string]*KeyRule
	meshRule                 string
	peeringRule              string
	nodeRules                map[string]*NodeRule
	nodePrefixRules          map[string]*NodeRule
	operatorRule             string
	preparedQueryRules       map[string]*PreparedQueryRule
	preparedQueryPrefixRules map[string]*PreparedQueryRule
	serviceRules             map[string]*ServiceRule
	servicePrefixRules       map[string]*ServiceRule
	sessionRules             map[string]*SessionRule
	sessionPrefixRules       map[string]*SessionRule
}

func (p *policyRulesMergeContext) init() {
	p.aclRule = ""
	p.agentRules = make(map[string]*AgentRule)
	p.agentPrefixRules = make(map[string]*AgentRule)
	p.eventRules = make(map[string]*EventRule)
	p.eventPrefixRules = make(map[string]*EventRule)
	p.keyringRule = ""
	p.keyRules = make(map[string]*KeyRule)
	p.keyPrefixRules = make(map[string]*KeyRule)
	p.meshRule = ""
	p.peeringRule = ""
	p.nodeRules = make(map[string]*NodeRule)
	p.nodePrefixRules = make(map[string]*NodeRule)
	p.operatorRule = ""
	p.preparedQueryRules = make(map[string]*PreparedQueryRule)
	p.preparedQueryPrefixRules = make(map[string]*PreparedQueryRule)
	p.serviceRules = make(map[string]*ServiceRule)
	p.servicePrefixRules = make(map[string]*ServiceRule)
	p.sessionRules = make(map[string]*SessionRule)
	p.sessionPrefixRules = make(map[string]*SessionRule)
}

// mergeableRule is a rule that the merger keeps one of for each name.
type mergeableRule interface {
	mergeName() string
	mergePolicy() string
}

func (r *AgentRule) mergeName() string           { return r.Node }
func (r *AgentRule) mergePolicy() string         { return r.Policy }
func (r *EventRule) mergeName() string           { return r.Event }
func (r *EventRule) mergePolicy() string         { return r.Policy }
func (r *KeyRule) mergeName() string             { return r.Prefix }
func (r *KeyRule) mergePolicy() string           { return r.Policy }
func (r *NodeRule) mergeName() string            { return r.Name }
func (r *NodeRule) mergePolicy() string          { return r.Policy }
func (r *PreparedQueryRule) mergeName() string   { return r.Prefix }
func (r *PreparedQueryRule) mergePolicy() string { return r.Policy }
func (r *SessionRule) mergeName() string         { return r.Node }
func (r *SessionRule) mergePolicy() string       { return r.Policy }

// mergeRules keeps, for each name, the rule with the policy that has the
// highest priority. When two rules have the same policy, the last one stays.
func mergeRules[R mergeableRule](dst map[string]R, rules []R) {
	for _, r := range rules {
		existing, found := dst[r.mergeName()]
		if found && !takesPrecedenceOver(r.mergePolicy(), existing.mergePolicy()) {
			continue
		}
		dst[r.mergeName()] = r
	}
}

// mergeServiceRules merges the service policy and the intentions policy of
// the rules for one name on their own. It changes the first rule for a name.
func mergeServiceRules(dst map[string]*ServiceRule, rules []*ServiceRule) {
	for _, sp := range rules {
		existing, found := dst[sp.Name]
		if !found {
			dst[sp.Name] = sp
			continue
		}
		if takesPrecedenceOver(sp.Policy, existing.Policy) {
			existing.Policy = sp.Policy
			existing.EnterpriseRule = sp.EnterpriseRule
		}
		if takesPrecedenceOver(sp.Intentions, existing.Intentions) {
			existing.Intentions = sp.Intentions
		}
	}
}

func (p *policyRulesMergeContext) merge(policy *PolicyRules) {
	assert.That(policy != nil, "merge needs the policy rules")
	p.aclRule = strongerPolicy(policy.ACL, p.aclRule)
	p.keyringRule = strongerPolicy(policy.Keyring, p.keyringRule)
	p.meshRule = strongerPolicy(policy.Mesh, p.meshRule)
	p.peeringRule = strongerPolicy(policy.Peering, p.peeringRule)
	p.operatorRule = strongerPolicy(policy.Operator, p.operatorRule)

	mergeRules(p.agentRules, policy.Agents)
	mergeRules(p.agentPrefixRules, policy.AgentPrefixes)
	mergeRules(p.eventRules, policy.Events)
	mergeRules(p.eventPrefixRules, policy.EventPrefixes)
	mergeKeyRules(p.keyRules, policy.Keys)
	mergeKeyRules(p.keyPrefixRules, policy.KeyPrefixes)
	mergeRules(p.nodeRules, policy.Nodes)
	mergeRules(p.nodePrefixRules, policy.NodePrefixes)
	mergeRules(p.preparedQueryRules, policy.PreparedQueries)
	mergeRules(p.preparedQueryPrefixRules, policy.PreparedQueryPrefixes)
	mergeServiceRules(p.serviceRules, policy.Services)
	mergeServiceRules(p.servicePrefixRules, policy.ServicePrefixes)
	mergeRules(p.sessionRules, policy.Sessions)
	mergeRules(p.sessionPrefixRules, policy.SessionPrefixes)
}

// strongerPolicy gives the next policy when it has a higher priority than
// the current policy. Else it gives the current policy.
func strongerPolicy(next, current string) string {
	if takesPrecedenceOver(next, current) {
		return next
	}
	return current
}

// ruleValues gives the rules of a map in a slice that is not nil.
func ruleValues[R any](rules map[string]R) []R {
	out := make([]R, 0, len(rules))
	for _, r := range rules {
		out = append(out, r)
	}
	return out
}

func (p *policyRulesMergeContext) fill(merged *PolicyRules) {
	assert.That(merged != nil, "fill needs the policy rules")
	merged.ACL = p.aclRule
	merged.Keyring = p.keyringRule
	merged.Operator = p.operatorRule
	merged.Mesh = p.meshRule
	merged.Peering = p.peeringRule

	merged.Agents = ruleValues(p.agentRules)
	merged.AgentPrefixes = ruleValues(p.agentPrefixRules)
	merged.Events = ruleValues(p.eventRules)
	merged.EventPrefixes = ruleValues(p.eventPrefixRules)
	merged.Keys = ruleValues(p.keyRules)
	merged.KeyPrefixes = ruleValues(p.keyPrefixRules)
	merged.Nodes = ruleValues(p.nodeRules)
	merged.NodePrefixes = ruleValues(p.nodePrefixRules)
	merged.PreparedQueries = ruleValues(p.preparedQueryRules)
	merged.PreparedQueryPrefixes = ruleValues(p.preparedQueryPrefixRules)
	merged.Services = ruleValues(p.serviceRules)
	merged.ServicePrefixes = ruleValues(p.servicePrefixRules)
	merged.Sessions = ruleValues(p.sessionRules)
	merged.SessionPrefixes = ruleValues(p.sessionPrefixRules)
}

// PolicyMerger merges a list of policies into one policy. For each name, the
// policy with the highest priority stays.
type PolicyMerger struct {
	policyRulesMergeContext
	enterprisePolicyRulesMergeContext
}

func (m *PolicyMerger) init() {
	m.policyRulesMergeContext.init()
	m.enterprisePolicyRulesMergeContext.init()
}

// Merge adds the rules of a policy to the merged policy.
func (m *PolicyMerger) Merge(policy *Policy) {
	m.policyRulesMergeContext.merge(&policy.PolicyRules)
	m.enterprisePolicyRulesMergeContext.merge(&policy.EnterprisePolicyRules)
}

// Policy gives the merged policy.
func (m *PolicyMerger) Policy() *Policy {
	merged := &Policy{}
	m.policyRulesMergeContext.fill(&merged.PolicyRules)
	m.enterprisePolicyRulesMergeContext.fill(&merged.EnterprisePolicyRules)

	return merged
}

// MergePolicies merges a list of policies into one policy.
func MergePolicies(policies []*Policy) *Policy {
	var merger PolicyMerger
	merger.init()
	for _, p := range policies {
		merger.Merge(p)
	}

	return merger.Policy()
}
