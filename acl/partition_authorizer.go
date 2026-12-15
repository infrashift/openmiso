// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"sort"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

// partitionPrefixAuthorizer is the authorizer of one partition_prefix block.
type partitionPrefixAuthorizer struct {
	prefix string
	authz  *namespacedAuthorizer
}

// partitionedAuthorizer uses the rules of the partition of each resource
// (ADR-0025). For a resource, it uses the exact partition block, the block
// of the longest partition prefix and then the rules of the token. The rules
// of the token apply only in the partition of the token. The partition
// blocks and the rules for the whole cluster apply only to a token in the
// default partition.
type partitionedAuthorizer struct {
	// home is the partition of the token. "" is the default partition.
	home string
	// homeAuthz has the rules of the token in its partition.
	homeAuthz *namespacedAuthorizer
	// exact has the authorizer of each partition block.
	exact map[string]*namespacedAuthorizer
	// prefixes has the partition_prefix blocks, the longest prefix first.
	prefixes []partitionPrefixAuthorizer
	// exports reads the exported services of the other partitions. It is nil
	// when the exports give no access.
	exports ExportFetcher
}

// maxPartitionChain is the maximum number of authorizers for one partition:
// the exact block, the prefix block and the rules of the token.
const maxPartitionChain = 3

// newPartitionedAuthorizer gives the authorizer of the merged policy for a
// token in the partition home and the namespace homeNS. The partition
// blocks apply only to a token in the default partition. The top-level
// rules of a block apply in the default namespace of its partition.
func newPartitionedAuthorizer(merged *Policy, home, homeNS string, conf *Config) (*partitionedAuthorizer, error) {
	homeAuthz, err := newNamespacedAuthorizer(merged, homeNS, conf)
	if err != nil {
		return nil, err
	}
	a := &partitionedAuthorizer{home: home, homeAuthz: homeAuthz, exact: make(map[string]*namespacedAuthorizer)}
	if conf != nil {
		a.exports = conf.Exports
	}
	if home != "" {
		return a, nil
	}
	for _, b := range merged.Partitions {
		blockAuthz, err := newPartitionBlockAuthorizer(b, conf)
		if err != nil {
			return nil, err
		}
		a.exact[b.Name] = blockAuthz
	}
	for _, b := range merged.PartitionPrefixes {
		blockAuthz, err := newPartitionBlockAuthorizer(b, conf)
		if err != nil {
			return nil, err
		}
		a.prefixes = append(a.prefixes, partitionPrefixAuthorizer{prefix: b.Name, authz: blockAuthz})
	}
	sort.SliceStable(a.prefixes, func(i, j int) bool { return len(a.prefixes[i].prefix) > len(a.prefixes[j].prefix) })
	return a, nil
}

// newPartitionBlockAuthorizer gives the authorizer of one partition block.
// The block is like a policy of a token in the default namespace of the
// partition.
func newPartitionBlockAuthorizer(b *PartitionRule, conf *Config) (*namespacedAuthorizer, error) {
	p := &Policy{PolicyRules: b.PolicyRules}
	p.Namespaces = b.Namespaces
	p.NamespacePrefixes = b.NamespacePrefixes
	return newNamespacedAuthorizer(p, "", conf)
}

// partitionOf gives the partition of the context in the normal form. The
// wildcard gives the partition of the token.
func (a *partitionedAuthorizer) partitionOf(ctx *AuthorizerContext) string {
	p := ctx.PartitionOrEmpty()
	if p == WildcardPartitionName {
		return a.home
	}
	return p
}

// chain gives the authorizers for the partition of the context, in the
// order of use, and their number. The order is the exact block, the longest
// prefix block that matches and the rules of the token.
func (a *partitionedAuthorizer) chain(ctx *AuthorizerContext) (out [maxPartitionChain]*namespacedAuthorizer, n int) {
	p := a.partitionOf(ctx)
	name := PartitionOrDefault(p)
	if block, ok := a.exact[name]; ok {
		out[n] = block
		n++
	}
	for _, pre := range a.prefixes {
		if strings.HasPrefix(name, pre.prefix) {
			out[n] = pre.authz
			n++
			break
		}
	}
	if p == a.home {
		out[n] = a.homeAuthz
		n++
	}
	assert.That(n <= maxPartitionChain, "a partition chain has at most three authorizers")
	return out, n
}

// NamespaceDecision gives the decision to read or write the namespace name
// of the partition itself (ADR-0024, ADR-0025).
func (a *partitionedAuthorizer) NamespaceDecision(partition, name string, write bool) EnforcementDecision {
	chain, n := a.chain(&AuthorizerContext{Partition: partition})
	for i := range n {
		if d := chain[i].namespaceDecision(name, write); d != Default {
			return d
		}
	}
	return Default
}

// PartitionDecision gives the decision to read or write the partition name
// itself (ADR-0025). A token can read its own partition and each partition
// that a partition block matches. The operator rules give the other access.
func (a *partitionedAuthorizer) PartitionDecision(name string, write bool) EnforcementDecision {
	if write {
		return Default
	}
	name = NormalizePartition(name)
	if name == a.home {
		return Allow
	}
	if _, n := a.chain(&AuthorizerContext{Partition: name}); n > 0 {
		return Allow
	}
	return Default
}

// ToAllowAuthorizer wraps the authorizer in an AllowAuthorizer.
func (a *partitionedAuthorizer) ToAllowAuthorizer() AllowAuthorizer {
	return AllowAuthorizer{Authorizer: a}
}

// ACLRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) ACLRead(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ACLRead(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ACLWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) ACLWrite(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ACLWrite(ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionDefaultAllow uses the rules of the partition of the context.
func (a *partitionedAuthorizer) IntentionDefaultAllow(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionDefaultAllow(ctx); d != Default {
			return d
		}
	}
	return Default
}

// MeshRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) MeshRead(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].MeshRead(ctx); d != Default {
			return d
		}
	}
	return Default
}

// MeshWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) MeshWrite(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].MeshWrite(ctx); d != Default {
			return d
		}
	}
	return Default
}

// PeeringRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) PeeringRead(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].PeeringRead(ctx); d != Default {
			return d
		}
	}
	return Default
}

// PeeringWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) PeeringWrite(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].PeeringWrite(ctx); d != Default {
			return d
		}
	}
	return Default
}

// NodeReadAll uses the rules of the partition of the context.
func (a *partitionedAuthorizer) NodeReadAll(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].NodeReadAll(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceReadAll uses the rules of the partition of the context.
func (a *partitionedAuthorizer) ServiceReadAll(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceReadAll(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceWriteAny uses the rules of the partition of the context.
func (a *partitionedAuthorizer) ServiceWriteAny(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceWriteAny(ctx); d != Default {
			return d
		}
	}
	return Default
}

// AgentRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) AgentRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].AgentRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// AgentWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) AgentWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].AgentWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) IntentionRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) IntentionWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyList uses the rules of the partition of the context.
func (a *partitionedAuthorizer) KeyList(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyList(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) KeyRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) KeyWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyWritePrefix uses the rules of the partition of the context.
func (a *partitionedAuthorizer) KeyWritePrefix(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyWritePrefix(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// NodeRead uses the rules of the partition of the context. When they give no
// decision, an export of that partition can give read access.
func (a *partitionedAuthorizer) NodeRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if d := a.nodeReadByRules(name, ctx); d != Default {
		return d
	}
	if a.exportedNodeRead(name, ctx) {
		return Allow
	}
	return Default
}

// nodeReadByRules gives the decision of the rules of the partition of the
// context, without the exports.
func (a *partitionedAuthorizer) nodeReadByRules(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].NodeRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// NodeWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) NodeWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].NodeWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceRead uses the rules of the partition of the context. When they give
// no decision, an export of that partition can give read access.
func (a *partitionedAuthorizer) ServiceRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if d := a.serviceReadByRules(name, ctx); d != Default {
		return d
	}
	if a.exportedServiceRead(name, ctx) {
		return Allow
	}
	return Default
}

// serviceReadByRules gives the decision of the rules of the partition of the
// context, without the exports.
func (a *partitionedAuthorizer) serviceReadByRules(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) ServiceWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// SessionRead uses the rules of the partition of the context.
func (a *partitionedAuthorizer) SessionRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].SessionRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// SessionWrite uses the rules of the partition of the context.
func (a *partitionedAuthorizer) SessionWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].SessionWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyringRead uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) KeyringRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.KeyringRead(ctx)
}

// KeyringWrite uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) KeyringWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.KeyringWrite(ctx)
}

// OperatorRead uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) OperatorRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.OperatorRead(ctx)
}

// OperatorWrite uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) OperatorWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.OperatorWrite(ctx)
}

// Snapshot uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) Snapshot(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.Snapshot(ctx)
}

// EventRead uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) EventRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.EventRead(name, ctx)
}

// EventWrite uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) EventWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.EventWrite(name, ctx)
}

// PreparedQueryRead uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) PreparedQueryRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PreparedQueryRead(name, ctx)
}

// PreparedQueryWrite uses the rules of a token in the default partition. The rule applies
// to the whole cluster.
func (a *partitionedAuthorizer) PreparedQueryWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PreparedQueryWrite(name, ctx)
}
