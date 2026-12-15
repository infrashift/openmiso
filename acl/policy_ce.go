// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"
	"strings"
)

// EnterprisePolicyMeta holds the enterprise data of a policy.
type EnterprisePolicyMeta struct {
	// Namespace is the namespace of the policy. An empty value is the
	// namespace default (ADR-0024).
	Namespace string
}

// namespaceOrEmpty gives the namespace of the policy, or "" for the
// namespace default. A nil m gives "".
func (m *EnterprisePolicyMeta) namespaceOrEmpty() string {
	if m == nil {
		return ""
	}
	return NormalizeNamespace(m.Namespace)
}

// EnterpriseRule holds the enterprise part of a rule. OpenMiso keeps no data
// in it.
type EnterpriseRule struct{}

// Check checks the enterprise part of a rule. It has no checks.
func (r *EnterpriseRule) Check(string, *Config) error {
	return nil
}

// NamespaceRule holds the rules of one namespace block or one namespace
// prefix block (ADR-0024).
type NamespaceRule struct {
	// Name is the namespace name, or the prefix of a namespace_prefix block.
	Name string
	// Policy is the access to the namespace itself.
	Policy string
	// PolicyRules are the rules for the resources in the namespace.
	PolicyRules
}

// EnterprisePolicyRules holds the namespace blocks of a policy.
type EnterprisePolicyRules struct {
	// Namespaces are the namespace blocks.
	Namespaces []*NamespaceRule
	// NamespacePrefixes are the namespace_prefix blocks.
	NamespacePrefixes []*NamespaceRule
}

// Check checks the namespace blocks. An exact block needs a valid namespace
// name. A prefix block can have an empty prefix, which matches each
// namespace.
func (r *EnterprisePolicyRules) Check(conf *Config) error {
	for _, ns := range r.Namespaces {
		if err := ValidateNamespaceName(ns.Name); err != nil {
			return fmt.Errorf("namespace block: %w", err)
		}
		if err := ns.check(conf); err != nil {
			return fmt.Errorf("namespace %q: %w", ns.Name, err)
		}
	}
	for _, ns := range r.NamespacePrefixes {
		if ns.Name != strings.ToLower(ns.Name) {
			return fmt.Errorf("namespace_prefix %q: use lowercase letters", ns.Name)
		}
		if err := ns.check(conf); err != nil {
			return fmt.Errorf("namespace_prefix %q: %w", ns.Name, err)
		}
	}
	return nil
}

// check checks the access level of the block and its rules.
func (r *NamespaceRule) check(conf *Config) error {
	if r.Policy != "" && !isPolicyValid(r.Policy, false) {
		return fmt.Errorf("invalid policy: %s", r.Policy)
	}
	return r.Check(conf)
}

// errNamespacedPolicyRule is the error of a rule that a policy in a
// namespace other than default cannot have.
var errNamespacedPolicyRule = errors.New("a policy in a namespace other than default cannot have this rule") // semscope: allow(NASA-P10-06) sentinel error

func decodeRules(rules string, _ *Config, meta *EnterprisePolicyMeta) (*Policy, error) {
	p, err := parseCUERules(rules)
	if err != nil {
		return nil, fmt.Errorf("failed to parse ACL rules: %w", err)
	}
	if meta.namespaceOrEmpty() != "" {
		if err := checkNamespacedPolicy(p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// checkNamespacedPolicy checks a policy in a namespace other than default
// (ADR-0024). The policy cannot have a namespace block, an operator, event,
// keyring or query rule, or a node rule with write.
func checkNamespacedPolicy(p *Policy) error {
	switch {
	case len(p.Namespaces) > 0 || len(p.NamespacePrefixes) > 0:
		return fmt.Errorf("namespace block: %w", errNamespacedPolicyRule)
	case p.Operator != "":
		return fmt.Errorf("operator: %w", errNamespacedPolicyRule)
	case p.Keyring != "":
		return fmt.Errorf("keyring: %w", errNamespacedPolicyRule)
	case len(p.Events) > 0 || len(p.EventPrefixes) > 0:
		return fmt.Errorf("event: %w", errNamespacedPolicyRule)
	case len(p.PreparedQueries) > 0 || len(p.PreparedQueryPrefixes) > 0:
		return fmt.Errorf("query: %w", errNamespacedPolicyRule)
	}
	for _, list := range [][]*NodeRule{p.Nodes, p.NodePrefixes} {
		for _, n := range list {
			if n.Policy == PolicyWrite {
				return fmt.Errorf("node %q with write: %w", n.Name, errNamespacedPolicyRule)
			}
		}
	}
	return nil
}
