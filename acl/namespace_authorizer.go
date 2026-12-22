// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"sort"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

// namespacePrefixAuthorizer is the authorizer of one namespace_prefix block.
type namespacePrefixAuthorizer struct {
	prefix string
	authz  Authorizer
	// policy is the access to the namespaces themselves.
	policy string
}

// namespaceBlockAuthorizer is the authorizer of one namespace block.
type namespaceBlockAuthorizer struct {
	authz Authorizer
	// policy is the access to the namespace itself.
	policy string
}

// namespacedAuthorizer uses the rules of the namespace of each resource
// (ADR-0024). For a resource, it uses the exact namespace block, the block of
// the longest namespace prefix and then the top-level rules. The top-level
// rules apply only in the namespace of the token. The global rules apply only
// to a token in the namespace default. The nodes are not in a namespace, so
// its top-level node rules give access to a node in each namespace.
type namespacedAuthorizer struct {
	// home is the namespace of the token. "" is the namespace default.
	home string
	// homeAuthz has the top-level rules of the policies.
	homeAuthz Authorizer
	// exact has the authorizer of each namespace block.
	exact map[string]namespaceBlockAuthorizer
	// prefixes has the namespace_prefix blocks, the longest prefix first.
	prefixes []namespacePrefixAuthorizer
}

// maxNamespaceChain is the maximum number of authorizers for one namespace:
// the exact block, the prefix block and the top-level rules.
const maxNamespaceChain = 3

// newNamespacedAuthorizer gives the authorizer of the merged policy for a
// token in the namespace home. The namespace blocks apply only to a token in
// the namespace default.
func newNamespacedAuthorizer(merged *Policy, home string, conf *Config) (*namespacedAuthorizer, error) {
	homeAuthz, err := newPolicyAuthorizerFromRules(&merged.PolicyRules, conf)
	if err != nil {
		return nil, err
	}
	a := &namespacedAuthorizer{home: home, homeAuthz: homeAuthz, exact: make(map[string]namespaceBlockAuthorizer)}
	if home != "" {
		return a, nil
	}
	for _, b := range merged.Namespaces {
		blockAuthz, err := newPolicyAuthorizerFromRules(&b.PolicyRules, conf)
		if err != nil {
			return nil, err
		}
		a.exact[b.Name] = namespaceBlockAuthorizer{authz: blockAuthz, policy: b.Policy}
	}
	for _, b := range merged.NamespacePrefixes {
		blockAuthz, err := newPolicyAuthorizerFromRules(&b.PolicyRules, conf)
		if err != nil {
			return nil, err
		}
		a.prefixes = append(a.prefixes, namespacePrefixAuthorizer{prefix: b.Name, authz: blockAuthz, policy: b.Policy})
	}
	sort.SliceStable(a.prefixes, func(i, j int) bool { return len(a.prefixes[i].prefix) > len(a.prefixes[j].prefix) })
	return a, nil
}

// chain gives the authorizers for the namespace of the context, in the order
// of use, and their number. The order is the exact block, the longest prefix
// block that matches and the top-level rules. A wildcard context uses the
// namespace of the token. An object of a peer also uses it, because the
// namespace of a peer is not a local namespace.
func (a *namespacedAuthorizer) chain(ctx *AuthorizerContext) (out [maxNamespaceChain]Authorizer, n int) {
	return a.chainWith(ctx, false)
}

// nodeChain gives the authorizers for a read or a write of a node. The nodes
// are not in a namespace. So a token in the namespace default uses its
// top-level rules after the blocks of the namespace. A health result has a
// node and a service, so it also needs read access to the service in its
// namespace. A deregistration of a service in a namespace needs write access
// to the node, or to the service.
func (a *namespacedAuthorizer) nodeChain(ctx *AuthorizerContext) (out [maxNamespaceChain]Authorizer, n int) {
	return a.chainWith(ctx, a.home == "")
}

// chainWith gives the chain of the context. When top is true, the chain
// always ends with the top-level rules.
func (a *namespacedAuthorizer) chainWith(ctx *AuthorizerContext, top bool) (out [maxNamespaceChain]Authorizer, n int) {
	ns := ctx.NamespaceOrEmpty()
	if ns == WildcardName || ctx.PeerOrEmpty() != "" {
		ns = a.home
	}
	name := NamespaceOrDefault(ns)
	if block, ok := a.exact[name]; ok {
		out[n] = block.authz
		n++
	}
	for _, p := range a.prefixes {
		if strings.HasPrefix(name, p.prefix) {
			out[n] = p.authz
			n++
			break
		}
	}
	if ns == a.home || top {
		out[n] = a.homeAuthz
		n++
	}
	assert.That(n <= maxNamespaceChain, "a namespace chain has at most three authorizers")
	return out, n
}

// namespaceDecision gives the decision to read or write the namespace name
// itself (ADR-0024). A token can read its own namespace. The policy of the
// exact block or of the longest prefix block gives the access. A block
// without a policy gives read access.
func (a *namespacedAuthorizer) namespaceDecision(name string, write bool) EnforcementDecision {
	name = NamespaceOrDefault(NormalizeNamespace(name))
	if !write && name == NamespaceOrDefault(a.home) {
		return Allow
	}
	policy, found := a.blockPolicy(name)
	if !found {
		return Default
	}
	if policy == "" {
		policy = PolicyRead
	}
	access, err := AccessLevelFromString(policy)
	if err != nil {
		return Deny
	}
	if write {
		return enforce(access, AccessWrite)
	}
	return enforce(access, AccessRead)
}

// blockPolicy gives the policy of the exact block or of the longest prefix
// block of the namespace name. found is false when no block matches.
func (a *namespacedAuthorizer) blockPolicy(name string) (policy string, found bool) {
	if block, ok := a.exact[name]; ok {
		return block.policy, true
	}
	for _, p := range a.prefixes {
		if strings.HasPrefix(name, p.prefix) {
			return p.policy, true
		}
	}
	return "", false
}

// NodeWrite gives the decision to write the node. It uses the rules of the
// namespace of the context, and then the top-level rules, as NodeRead does.
// So the node identity of an agent can deregister a service of its node in
// each namespace. A token in a namespace other than default gets Default.
func (a *namespacedAuthorizer) NodeWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	chain, n := a.nodeChain(ctx)
	for i := range n {
		if d := chain[i].NodeWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// ToAllowAuthorizer wraps the authorizer in an AllowAuthorizer.
func (a *namespacedAuthorizer) ToAllowAuthorizer() AllowAuthorizer {
	return AllowAuthorizer{Authorizer: a}
}

// ACLRead uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ACLRead(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ACLRead(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ACLWrite uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ACLWrite(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ACLWrite(ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionDefaultAllow uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) IntentionDefaultAllow(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionDefaultAllow(ctx); d != Default {
			return d
		}
	}
	return Default
}

// NodeReadAll uses the rules of the namespace of the context, and then
// the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) NodeReadAll(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.nodeChain(ctx)
	for i := range n {
		if d := chain[i].NodeReadAll(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceReadAll uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ServiceReadAll(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceReadAll(ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceWriteAny uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ServiceWriteAny(ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceWriteAny(ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionRead uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) IntentionRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// IntentionWrite uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) IntentionWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].IntentionWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyList uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) KeyList(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyList(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyRead uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) KeyRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyWrite uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) KeyWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyWritePrefix uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) KeyWritePrefix(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].KeyWritePrefix(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// NodeRead uses the rules of the namespace of the context, and then
// the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) NodeRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.nodeChain(ctx)
	for i := range n {
		if d := chain[i].NodeRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceRead uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ServiceRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// ServiceWrite uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) ServiceWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].ServiceWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// SessionRead uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) SessionRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].SessionRead(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// SessionWrite uses the rules of the namespace of the context.
func (a *namespacedAuthorizer) SessionWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	chain, n := a.chain(ctx)
	for i := range n {
		if d := chain[i].SessionWrite(name, ctx); d != Default {
			return d
		}
	}
	return Default
}

// KeyringRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) KeyringRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.KeyringRead(ctx)
}

// KeyringWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) KeyringWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.KeyringWrite(ctx)
}

// MeshRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) MeshRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.MeshRead(ctx)
}

// MeshWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) MeshWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.MeshWrite(ctx)
}

// PeeringRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) PeeringRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PeeringRead(ctx)
}

// PeeringWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) PeeringWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PeeringWrite(ctx)
}

// OperatorRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) OperatorRead(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.OperatorRead(ctx)
}

// OperatorWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) OperatorWrite(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.OperatorWrite(ctx)
}

// Snapshot uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) Snapshot(ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.Snapshot(ctx)
}

// AgentRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) AgentRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.AgentRead(name, ctx)
}

// AgentWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) AgentWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.AgentWrite(name, ctx)
}

// EventRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) EventRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.EventRead(name, ctx)
}

// EventWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) EventWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.EventWrite(name, ctx)
}

// PreparedQueryRead uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) PreparedQueryRead(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PreparedQueryRead(name, ctx)
}

// PreparedQueryWrite uses the top-level rules of a token in the namespace default.
func (a *namespacedAuthorizer) PreparedQueryWrite(name string, ctx *AuthorizerContext) EnforcementDecision {
	if a.home != "" {
		return Default
	}
	return a.homeAuthz.PreparedQueryWrite(name, ctx)
}
