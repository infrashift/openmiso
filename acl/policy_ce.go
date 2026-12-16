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
	// Partition is the partition of the policy. An empty value is the
	// default partition (ADR-0025).
	Partition string
}

// namespaceOrEmpty gives the namespace of the policy, or "" for the
// namespace default. A nil m gives "".
func (m *EnterprisePolicyMeta) namespaceOrEmpty() string {
	if m == nil {
		return ""
	}
	return NormalizeNamespace(m.Namespace)
}

// partitionOrEmpty gives the partition of the policy, or "" for the default
// partition. A nil m gives "".
func (m *EnterprisePolicyMeta) partitionOrEmpty() string {
	if m == nil {
		return ""
	}
	return NormalizePartition(m.Partition)
}

// EnterpriseRule holds the enterprise part of a rule.
type EnterpriseRule struct {
	// Admissions are the admission policies of a key rule (ADR-0030). A rule
	// in a text has at most one. A merged rule can have more.
	Admissions []*Admission
}

// Check checks and compiles the admission policies of a rule with the access
// level.
func (r *EnterpriseRule) Check(access string, _ *Config) error {
	for _, a := range r.Admissions {
		if err := a.compile(access); err != nil {
			return fmt.Errorf("admission: %w", err)
		}
	}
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

// PartitionRule holds the rules of one partition block or one partition
// prefix block (ADR-0025). The top-level rules of the block apply in the
// default namespace of the partition. The namespace blocks apply in the
// namespaces of the partition.
type PartitionRule struct {
	// Name is the partition name, or the prefix of a partition_prefix block.
	Name string
	// PolicyRules are the rules for the resources in the partition.
	PolicyRules
	// Namespaces are the namespace blocks of the partition.
	Namespaces []*NamespaceRule
	// NamespacePrefixes are the namespace_prefix blocks of the partition.
	NamespacePrefixes []*NamespaceRule
}

// EnterprisePolicyRules holds the namespace and partition blocks of a
// policy.
type EnterprisePolicyRules struct {
	// Namespaces are the namespace blocks.
	Namespaces []*NamespaceRule
	// NamespacePrefixes are the namespace_prefix blocks.
	NamespacePrefixes []*NamespaceRule
	// Partitions are the partition blocks.
	Partitions []*PartitionRule
	// PartitionPrefixes are the partition_prefix blocks.
	PartitionPrefixes []*PartitionRule
}

// Check checks the namespace and partition blocks. An exact block needs a
// valid name. A prefix block can have an empty prefix, which matches each
// name.
func (r *EnterprisePolicyRules) Check(conf *Config) error {
	if err := r.checkNamespaceBlocks(conf); err != nil {
		return err
	}
	return r.checkPartitionBlocks(conf)
}

// checkNamespaceBlocks checks the namespace blocks.
func (r *EnterprisePolicyRules) checkNamespaceBlocks(conf *Config) error {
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

// checkPartitionBlocks checks the partition blocks.
func (r *EnterprisePolicyRules) checkPartitionBlocks(conf *Config) error {
	for _, p := range r.Partitions {
		if err := ValidatePartitionName(p.Name); err != nil {
			return fmt.Errorf("partition block: %w", err)
		}
		if err := p.check(conf); err != nil {
			return fmt.Errorf("partition %q: %w", p.Name, err)
		}
	}
	for _, p := range r.PartitionPrefixes {
		if p.Name != strings.ToLower(p.Name) {
			return fmt.Errorf("partition_prefix %q: use lowercase letters", p.Name)
		}
		if err := p.check(conf); err != nil {
			return fmt.Errorf("partition_prefix %q: %w", p.Name, err)
		}
	}
	return nil
}

// check checks the rules of the block and its namespace blocks.
func (r *PartitionRule) check(conf *Config) error {
	if err := r.Check(conf); err != nil {
		return err
	}
	inner := EnterprisePolicyRules{Namespaces: r.Namespaces, NamespacePrefixes: r.NamespacePrefixes}
	return inner.Check(conf)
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
	if meta.partitionOrEmpty() != "" {
		if err := checkPartitionedPolicy(p); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// errPartitionedPolicyRule is the error of a rule that a policy in a
// partition other than default cannot have.
//
// semscope: allow(NASA-P10-06) a sentinel error.
var errPartitionedPolicyRule = errors.New("a policy in a partition other than default cannot have this rule")

// checkPartitionedPolicy checks a policy in a partition other than default
// (ADR-0025). The policy cannot have a partition block, or an operator,
// keyring, event or query rule. These rules apply to the whole cluster.
func checkPartitionedPolicy(p *Policy) error {
	switch {
	case len(p.Partitions) > 0 || len(p.PartitionPrefixes) > 0:
		return fmt.Errorf("partition block: %w", errPartitionedPolicyRule)
	case p.Operator != "":
		return fmt.Errorf("operator: %w", errPartitionedPolicyRule)
	case p.Keyring != "":
		return fmt.Errorf("keyring: %w", errPartitionedPolicyRule)
	case len(p.Events) > 0 || len(p.EventPrefixes) > 0:
		return fmt.Errorf("event: %w", errPartitionedPolicyRule)
	case len(p.PreparedQueries) > 0 || len(p.PreparedQueryPrefixes) > 0:
		return fmt.Errorf("query: %w", errPartitionedPolicyRule)
	}
	return nil
}

// checkNamespacedPolicy checks a policy in a namespace other than default
// (ADR-0024). The policy cannot have a namespace block, an operator, event,
// keyring or query rule, or a node rule with write.
func checkNamespacedPolicy(p *Policy) error {
	switch {
	case len(p.Namespaces) > 0 || len(p.NamespacePrefixes) > 0:
		return fmt.Errorf("namespace block: %w", errNamespacedPolicyRule)
	case len(p.Partitions) > 0 || len(p.PartitionPrefixes) > 0:
		return fmt.Errorf("partition block: %w", errNamespacedPolicyRule)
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
