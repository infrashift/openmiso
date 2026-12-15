// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// namespaceMeta gives the meta of the namespace ns in the default
// partition. The wildcard namespace stays the wildcard.
func namespaceMeta(ns string) *acl.EnterpriseMeta {
	entMeta := NewEnterpriseMetaInDefaultPartition(acl.NormalizeNamespace(ns))
	return &entMeta
}

// SourceEnterpriseMeta gives the namespace of the source (ADR-0024).
func (ixn *Intention) SourceEnterpriseMeta() *acl.EnterpriseMeta {
	return namespaceMeta(ixn.SourceNS)
}

// DestinationEnterpriseMeta gives the namespace of the destination
// (ADR-0024).
func (ixn *Intention) DestinationEnterpriseMeta() *acl.EnterpriseMeta {
	return namespaceMeta(ixn.DestinationNS)
}

// GetEnterpriseMeta gives the namespace of the match entry (ADR-0024).
func (e *IntentionMatchEntry) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return namespaceMeta(e.Namespace)
}

// SourceEnterpriseMeta gives the namespace of the source (ADR-0024).
func (e *IntentionQueryExact) SourceEnterpriseMeta() *acl.EnterpriseMeta {
	return namespaceMeta(e.SourceNS)
}

// DestinationEnterpriseMeta gives the namespace of the destination
// (ADR-0024).
func (e *IntentionQueryExact) DestinationEnterpriseMeta() *acl.EnterpriseMeta {
	return namespaceMeta(e.DestinationNS)
}

// FillAuthzContext sets in ctx the namespace of the destination when
// destination is true, else the namespace of the source (ADR-0024).
func (ixn *Intention) FillAuthzContext(ctx *acl.AuthorizerContext, destination bool) {
	if ctx == nil {
		return
	}
	if destination {
		ctx.Namespace = acl.NormalizeNamespace(ixn.DestinationNS)
		return
	}
	ctx.Namespace = acl.NormalizeNamespace(ixn.SourceNS)
}

// FillAuthzContext sets the namespace of the entry in ctx (ADR-0024).
func (e *IntentionMatchEntry) FillAuthzContext(ctx *acl.AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Namespace = acl.NormalizeNamespace(e.Namespace)
}

// FillAuthzContext sets the namespace of the destination in ctx. The ACL
// check of an intention check uses the destination (ADR-0024).
func (q *IntentionQueryCheck) FillAuthzContext(ctx *acl.AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Namespace = acl.NormalizeNamespace(q.DestinationNS)
}

// FillPartitionAndNamespace will fill in empty source and destination partition/namespaces.
// If fillDefault is true, all fields are defaulted when the given enterprise meta does not
// specify them.
//
// fillDefault MUST be true on servers to ensure that all fields are populated on writes.
// fillDefault MUST be false on clients so that servers can correctly fill in the
// namespace/partition of the ACL token.
func (ixn *Intention) FillPartitionAndNamespace(entMeta *acl.EnterpriseMeta, fillDefault bool) {
	if ixn == nil {
		return
	}
	var ns = entMeta.NamespaceOrEmpty()
	if fillDefault {
		if ns == "" {
			ns = IntentionDefaultNamespace
		}
	}
	if ixn.SourceNS == "" {
		ixn.SourceNS = ns
	}
	if ixn.DestinationNS == "" {
		ixn.DestinationNS = ns
	}

	ixn.SourcePartition = ""
	ixn.DestinationPartition = ""
}

func (ixn *Intention) SourcePartitionOrDefault() string {
	return "default"
}
