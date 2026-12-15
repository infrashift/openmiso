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

// enterprisePolicyRulesMergeContext merges the namespace blocks of the
// policies. The blocks with the same name merge into one block (ADR-0024).
type enterprisePolicyRulesMergeContext struct {
	namespaces map[string]*namespaceMerge
	prefixes   map[string]*namespaceMerge
}

func (ctx *enterprisePolicyRulesMergeContext) init() {
	ctx.namespaces = make(map[string]*namespaceMerge)
	ctx.prefixes = make(map[string]*namespaceMerge)
}

func (ctx *enterprisePolicyRulesMergeContext) merge(rules *EnterprisePolicyRules) {
	mergeNamespaceBlocks(ctx.namespaces, rules.Namespaces)
	mergeNamespaceBlocks(ctx.prefixes, rules.NamespacePrefixes)
}

func (ctx *enterprisePolicyRulesMergeContext) fill(merged *EnterprisePolicyRules) {
	merged.Namespaces = filledNamespaceBlocks(ctx.namespaces)
	merged.NamespacePrefixes = filledNamespaceBlocks(ctx.prefixes)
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
