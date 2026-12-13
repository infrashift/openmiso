// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

// The access levels as text in a policy.
const (
	PolicyDeny  = "deny"
	PolicyRead  = "read"
	PolicyList  = "list"
	PolicyWrite = "write"
)

// AccessLevel is the access that a rule gives or that an operation needs.
type AccessLevel int

// The access levels. A higher level includes the lower levels, but deny
// includes none.
const (
	AccessUnknown AccessLevel = iota
	AccessDeny
	AccessRead
	AccessList
	AccessWrite
)

// String gives the access level as text in a policy.
func (l AccessLevel) String() string {
	switch l {
	case AccessDeny:
		return PolicyDeny
	case AccessRead:
		return PolicyRead
	case AccessList:
		return PolicyList
	case AccessWrite:
		return PolicyWrite
	default:
		return "unknown"
	}
}

// AccessLevelFromString parses an access level. The case of the text has no
// effect.
func AccessLevelFromString(level string) (AccessLevel, error) {
	switch strings.ToLower(level) {
	case PolicyDeny:
		return AccessDeny, nil
	case PolicyRead:
		return AccessRead, nil
	case PolicyList:
		return AccessList, nil
	case PolicyWrite:
		return AccessWrite, nil
	default:
		return AccessUnknown, fmt.Errorf("%q is not a valid access level", level)
	}
}

// PolicyRules holds the rules of a policy for each type of resource.
type PolicyRules struct {
	ACL                   string
	Agents                []*AgentRule
	AgentPrefixes         []*AgentRule
	Keys                  []*KeyRule
	KeyPrefixes           []*KeyRule
	Nodes                 []*NodeRule
	NodePrefixes          []*NodeRule
	Services              []*ServiceRule
	ServicePrefixes       []*ServiceRule
	Sessions              []*SessionRule
	SessionPrefixes       []*SessionRule
	Events                []*EventRule
	EventPrefixes         []*EventRule
	PreparedQueries       []*PreparedQueryRule
	PreparedQueryPrefixes []*PreparedQueryRule
	Keyring               string
	Operator              string
	Mesh                  string
	Peering               string
}

// Policy holds the rules of an ACL policy.
type Policy struct {
	PolicyRules
	EnterprisePolicyRules
}

// AgentRule is a rule for the agent endpoints of the nodes with a name or a
// name prefix.
type AgentRule struct {
	Node   string
	Policy string
}

// KeyRule represents a rule for a key
type KeyRule struct {
	Prefix string
	Policy string

	EnterpriseRule
}

// NodeRule represents a rule for a node
type NodeRule struct {
	Name   string
	Policy string

	EnterpriseRule
}

// ServiceRule represents a policy for a service
type ServiceRule struct {
	Name   string
	Policy string

	// Intentions is the policy for the intentions that have this service
	// as the target. When it is empty, Policy sets the intentions policy.
	Intentions string

	EnterpriseRule
}

// SessionRule is a rule to create sessions for the nodes with a name or a
// name prefix.
type SessionRule struct {
	Node   string
	Policy string
}

// EventRule represents a user event rule.
type EventRule struct {
	Event  string
	Policy string
}

// PreparedQueryRule represents a prepared query rule.
type PreparedQueryRule struct {
	Prefix string
	Policy string
}

// isPolicyValid makes sure the given string matches one of the valid policies.
func isPolicyValid(policy string, allowList bool) bool {
	access, err := AccessLevelFromString(policy)
	if err != nil {
		return false
	}
	if access == AccessList && !allowList {
		return false
	}
	return true
}

// Check checks the access level of each rule. A policy that is empty is
// valid for the rules of one level, for example acl and keyring.
func (pr *PolicyRules) Check(conf *Config) error {
	assert.That(pr != nil, "Check needs the policy rules")
	if err := pr.validateSingle(); err != nil {
		return err
	}
	if err := pr.validateAgentsAndKeys(conf); err != nil {
		return err
	}
	if err := pr.validateNodes(conf); err != nil {
		return err
	}
	if err := pr.validateServices(conf); err != nil {
		return err
	}
	return pr.validateSessionsEventsQueries()
}

// validateSingle checks the rules that have one level for all resources.
func (pr *PolicyRules) validateSingle() error {
	single := []struct{ name, policy string }{
		{"acl", pr.ACL},
		{"keyring", pr.Keyring},
		{"operator", pr.Operator},
		{"mesh", pr.Mesh},
		{"peering", pr.Peering},
	}
	for _, p := range single {
		if p.policy != "" && !isPolicyValid(p.policy, false) {
			return fmt.Errorf("invalid %s policy: %#v", p.name, p.policy)
		}
	}
	return nil
}

func (pr *PolicyRules) validateAgentsAndKeys(conf *Config) error {
	for _, ap := range pr.Agents {
		if !isPolicyValid(ap.Policy, false) {
			return fmt.Errorf("invalid agent policy: %#v", ap)
		}
	}
	for _, ap := range pr.AgentPrefixes {
		if !isPolicyValid(ap.Policy, false) {
			return fmt.Errorf("invalid agent_prefix policy: %#v", ap)
		}
	}
	for _, kp := range pr.Keys {
		if err := validateKeyRule("key", kp, conf); err != nil {
			return err
		}
	}
	for _, kp := range pr.KeyPrefixes {
		if err := validateKeyRule("key_prefix", kp, conf); err != nil {
			return err
		}
	}
	return nil
}

func validateKeyRule(kind string, kp *KeyRule, conf *Config) error {
	if !isPolicyValid(kp.Policy, true) {
		return fmt.Errorf("invalid %s policy: %#v", kind, *kp)
	}
	if err := kp.Check(kp.Policy, conf); err != nil {
		return fmt.Errorf("invalid %s enterprise policy: %#v, got error: %w", kind, *kp, err)
	}
	return nil
}

func (pr *PolicyRules) validateNodes(conf *Config) error {
	for _, np := range pr.Nodes {
		if err := validateNodeRule("node", np, conf); err != nil {
			return err
		}
	}
	for _, np := range pr.NodePrefixes {
		if err := validateNodeRule("node_prefix", np, conf); err != nil {
			return err
		}
	}
	return nil
}

func validateNodeRule(kind string, np *NodeRule, conf *Config) error {
	if !isPolicyValid(np.Policy, false) {
		return fmt.Errorf("invalid %s policy: %#v", kind, *np)
	}
	if err := np.Check(np.Policy, conf); err != nil {
		return fmt.Errorf("invalid %s enterprise policy: %#v, got error: %w", kind, *np, err)
	}
	return nil
}

func (pr *PolicyRules) validateServices(conf *Config) error {
	for _, sp := range pr.Services {
		if err := validateServiceRule("service", sp, conf); err != nil {
			return err
		}
	}
	for _, sp := range pr.ServicePrefixes {
		if err := validateServiceRule("service_prefix", sp, conf); err != nil {
			return err
		}
	}
	return nil
}

func validateServiceRule(kind string, sp *ServiceRule, conf *Config) error {
	if !isPolicyValid(sp.Policy, false) {
		return fmt.Errorf("invalid %s policy: %#v", kind, *sp)
	}
	if sp.Intentions != "" && !isPolicyValid(sp.Intentions, false) {
		return fmt.Errorf("invalid %s intentions policy: %#v", kind, *sp)
	}
	if err := sp.Check(sp.Policy, conf); err != nil {
		return fmt.Errorf("invalid %s enterprise policy: %#v, got error: %w", kind, *sp, err)
	}
	return nil
}

// prefixSuffix is the suffix of the name of a prefix rule list.
const prefixSuffix = "_prefix"

// namedRule is a rule that has only a name and a policy.
type namedRule struct {
	kind, name, policy string
}

// validateSessionsEventsQueries checks the rules that have only a name and a
// policy.
func (pr *PolicyRules) validateSessionsEventsQueries() error {
	named := make([]namedRule, 0, len(pr.Sessions)+len(pr.SessionPrefixes)+len(pr.Events)+
		len(pr.EventPrefixes)+len(pr.PreparedQueries)+len(pr.PreparedQueryPrefixes))
	for _, r := range pr.Sessions {
		named = append(named, namedRule{string(ResourceSession), r.Node, r.Policy})
	}
	for _, r := range pr.SessionPrefixes {
		named = append(named, namedRule{string(ResourceSession) + prefixSuffix, r.Node, r.Policy})
	}
	for _, r := range pr.Events {
		named = append(named, namedRule{string(ResourceEvent), r.Event, r.Policy})
	}
	for _, r := range pr.EventPrefixes {
		named = append(named, namedRule{string(ResourceEvent) + prefixSuffix, r.Event, r.Policy})
	}
	for _, r := range pr.PreparedQueries {
		named = append(named, namedRule{string(ResourceQuery), r.Prefix, r.Policy})
	}
	for _, r := range pr.PreparedQueryPrefixes {
		named = append(named, namedRule{string(ResourceQuery) + prefixSuffix, r.Prefix, r.Policy})
	}
	for _, r := range named {
		if !isPolicyValid(r.policy, false) {
			return fmt.Errorf("invalid %s policy %q for %q", r.kind, r.policy, r.name)
		}
	}
	return nil
}

func parse(rules string, conf *Config, meta *EnterprisePolicyMeta) (*Policy, error) {
	p, err := decodeRules(rules, conf, meta)
	if err != nil {
		return nil, err
	}

	if err := p.PolicyRules.Check(conf); err != nil {
		return nil, err
	}

	if err := p.EnterprisePolicyRules.Check(conf); err != nil {
		return nil, err
	}

	return p, nil
}

// NewPolicyFromSource parses and checks the CUE text of the ACL rules. An
// empty text gives an empty policy.
func NewPolicyFromSource(rules string, conf *Config, meta *EnterprisePolicyMeta) (*Policy, error) {
	if rules == "" {
		return &Policy{}, nil
	}
	return parse(rules, conf, meta)
}

// takesPrecedenceOver reports whether permission a has a higher priority than
// permission b. Deny has the highest priority, then write, list and read.
func takesPrecedenceOver(a, b string) bool {
	if a == PolicyDeny {
		return true
	} else if b == PolicyDeny {
		return false
	}

	if a == PolicyWrite {
		return true
	} else if b == PolicyWrite {
		return false
	}

	if a == PolicyList {
		return true
	} else if b == PolicyList {
		return false
	}

	if a == PolicyRead {
		return true
	} else if b == PolicyRead {
		return false
	}

	return false
}
