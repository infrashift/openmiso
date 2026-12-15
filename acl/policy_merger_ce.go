// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import "sort"

// namespaceMerge holds the merged rules of the blocks of one namespace or
// one namespace prefix.
type namespaceMerge struct {
	policy string
	rules  policyRulesMergeContext
}

// partitionMerge holds the merged rules of the blocks of one partition or
// one partition prefix.
type partitionMerge struct {
	rules      policyRulesMergeContext
	namespaces map[string]*namespaceMerge
	prefixes   map[string]*namespaceMerge
}

// enterprisePolicyRulesMergeContext merges the namespace and partition
// blocks of the policies. The blocks with the same name merge into one
// block (ADR-0024, ADR-0025).
type enterprisePolicyRulesMergeContext struct {
	namespaces        map[string]*namespaceMerge
	prefixes          map[string]*namespaceMerge
	partitions        map[string]*partitionMerge
	partitionPrefixes map[string]*partitionMerge
}

func (ctx *enterprisePolicyRulesMergeContext) init() {
	ctx.namespaces = make(map[string]*namespaceMerge)
	ctx.prefixes = make(map[string]*namespaceMerge)
	ctx.partitions = make(map[string]*partitionMerge)
	ctx.partitionPrefixes = make(map[string]*partitionMerge)
}

func (ctx *enterprisePolicyRulesMergeContext) merge(rules *EnterprisePolicyRules) {
	mergeNamespaceBlocks(ctx.namespaces, rules.Namespaces)
	mergeNamespaceBlocks(ctx.prefixes, rules.NamespacePrefixes)
	mergePartitionBlocks(ctx.partitions, rules.Partitions)
	mergePartitionBlocks(ctx.partitionPrefixes, rules.PartitionPrefixes)
}

func (ctx *enterprisePolicyRulesMergeContext) fill(merged *EnterprisePolicyRules) {
	merged.Namespaces = filledNamespaceBlocks(ctx.namespaces)
	merged.NamespacePrefixes = filledNamespaceBlocks(ctx.prefixes)
	merged.Partitions = filledPartitionBlocks(ctx.partitions)
	merged.PartitionPrefixes = filledPartitionBlocks(ctx.partitionPrefixes)
}

// mergePartitionBlocks adds the blocks to dst, with their namespace blocks.
func mergePartitionBlocks(dst map[string]*partitionMerge, blocks []*PartitionRule) {
	for _, b := range blocks {
		m, found := dst[b.Name]
		if !found {
			m = &partitionMerge{
				namespaces: make(map[string]*namespaceMerge),
				prefixes:   make(map[string]*namespaceMerge),
			}
			m.rules.init()
			dst[b.Name] = m
		}
		m.rules.merge(&b.PolicyRules)
		mergeNamespaceBlocks(m.namespaces, b.Namespaces)
		mergeNamespaceBlocks(m.prefixes, b.NamespacePrefixes)
	}
}

// filledPartitionBlocks gives the merged blocks, sorted by name.
func filledPartitionBlocks(src map[string]*partitionMerge) []*PartitionRule {
	if len(src) == 0 {
		return nil
	}
	out := make([]*PartitionRule, 0, len(src))
	for name, m := range src {
		rule := &PartitionRule{Name: name}
		m.rules.fill(&rule.PolicyRules)
		rule.Namespaces = filledNamespaceBlocks(m.namespaces)
		rule.NamespacePrefixes = filledNamespaceBlocks(m.prefixes)
		out = append(out, rule)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// mergeNamespaceBlocks adds the blocks to dst. The access to the namespace
// with the highest priority stays.
func mergeNamespaceBlocks(dst map[string]*namespaceMerge, blocks []*NamespaceRule) {
	for _, b := range blocks {
		m, found := dst[b.Name]
		if !found {
			m = &namespaceMerge{}
			m.rules.init()
			dst[b.Name] = m
		}
		m.policy = strongerPolicy(b.Policy, m.policy)
		m.rules.merge(&b.PolicyRules)
	}
}

// filledNamespaceBlocks gives the merged blocks, sorted by name.
func filledNamespaceBlocks(src map[string]*namespaceMerge) []*NamespaceRule {
	if len(src) == 0 {
		return nil
	}
	out := make([]*NamespaceRule, 0, len(src))
	for name, m := range src {
		rule := &NamespaceRule{Name: name, Policy: m.policy}
		m.rules.fill(&rule.PolicyRules)
		out = append(out, rule)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
