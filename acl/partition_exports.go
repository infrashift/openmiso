// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"strings"
)

// exportContext gives the context of the same namespace in the partition of
// the token. ok is false when an export cannot give access to the resource.
// An export gives no access to a resource in the partition of the token or
// to a resource of a peer. Without a fetcher, no export gives access.
func (a *partitionedAuthorizer) exportContext(ctx *AuthorizerContext) (home *AuthorizerContext, ok bool) {
	if a.exports == nil || ctx.PeerOrEmpty() != "" || a.partitionOf(ctx) == a.home {
		return nil, false
	}
	return &AuthorizerContext{Partition: a.home, Namespace: ctx.NamespaceOrEmpty()}, true
}

// exportedServiceRead reports whether the token can read a service that
// another partition exports to the partition of the token. The rules of the
// token must also give service:read for the same name in the same namespace
// of its own partition (ADR-0025). For a sidecar proxy, the rule for the
// service is enough when no rule matches the name of the proxy.
func (a *partitionedAuthorizer) exportedServiceRead(name string, ctx *AuthorizerContext) bool {
	home, ok := a.exportContext(ctx)
	if !ok || name == "" || home.Namespace == WildcardName {
		return false
	}
	d := a.serviceReadByRules(name, home)
	if service, isProxy := strings.CutSuffix(name, SidecarProxySuffix); isProxy && d == Default {
		d = a.serviceReadByRules(service, home)
	}
	return d == Allow && a.exports.ServiceExported(a.partitionOf(ctx), home.Namespace, name, a.home)
}

// exportedNodeRead reports whether the token can read a node of another
// partition. The node must have an instance of a service that its partition
// exports to the partition of the token. The rules of the token must also
// give node:read for the same name in its own partition (ADR-0025).
func (a *partitionedAuthorizer) exportedNodeRead(name string, ctx *AuthorizerContext) bool {
	home, ok := a.exportContext(ctx)
	if !ok || name == "" {
		return false
	}
	return a.nodeReadByRules(name, home) == Allow && a.exports.NodeExported(a.partitionOf(ctx), name, a.home)
}
