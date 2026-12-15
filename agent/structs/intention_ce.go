// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// intentionMeta gives the meta of one end of an intention. The wildcard
// namespace stays the wildcard (ADR-0024, ADR-0025).
func intentionMeta(partition, ns string) *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(partition, ns)
	return &entMeta
}

// SourceEnterpriseMeta gives the partition and the namespace of the source.
func (ixn *Intention) SourceEnterpriseMeta() *acl.EnterpriseMeta {
	return intentionMeta(ixn.SourcePartition, ixn.SourceNS)
}

// DestinationEnterpriseMeta gives the partition and the namespace of the
// destination.
func (ixn *Intention) DestinationEnterpriseMeta() *acl.EnterpriseMeta {
	return intentionMeta(ixn.DestinationPartition, ixn.DestinationNS)
}

// GetEnterpriseMeta gives the partition and the namespace of the match
// entry.
func (e *IntentionMatchEntry) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return intentionMeta(e.Partition, e.Namespace)
}

// SourceEnterpriseMeta gives the partition and the namespace of the source.
func (e *IntentionQueryExact) SourceEnterpriseMeta() *acl.EnterpriseMeta {
	return intentionMeta(e.SourcePartition, e.SourceNS)
}

// DestinationEnterpriseMeta gives the partition and the namespace of the
// destination.
func (e *IntentionQueryExact) DestinationEnterpriseMeta() *acl.EnterpriseMeta {
	return intentionMeta(e.DestinationPartition, e.DestinationNS)
}

// FillAuthzContext sets in ctx the partition and the namespace of the
// destination when destination is true, else of the source.
func (ixn *Intention) FillAuthzContext(ctx *acl.AuthorizerContext, destination bool) {
	if destination {
		ixn.DestinationEnterpriseMeta().FillAuthzContext(ctx)
		return
	}
	ixn.SourceEnterpriseMeta().FillAuthzContext(ctx)
}

// FillAuthzContext sets the partition and the namespace of the entry in ctx.
func (e *IntentionMatchEntry) FillAuthzContext(ctx *acl.AuthorizerContext) {
	e.GetEnterpriseMeta().FillAuthzContext(ctx)
}

// FillAuthzContext sets the partition and the namespace of the destination
// in ctx. The ACL check of an intention check uses the destination.
func (q *IntentionQueryCheck) FillAuthzContext(ctx *acl.AuthorizerContext) {
	intentionMeta(q.DestinationPartition, q.DestinationNS).FillAuthzContext(ctx)
}

// FillPartitionAndNamespace gives the empty partitions and namespaces of the
// source and the destination the values of entMeta. A source in a peer has
// no partition.
//
// Set fillDefault to true on a server, so that a write has all the values.
// Set it to false on a client. Then the server can use the values of the ACL
// token.
func (ixn *Intention) FillPartitionAndNamespace(entMeta *acl.EnterpriseMeta, fillDefault bool) {
	if ixn == nil {
		return
	}
	var ns, partition string
	if entMeta != nil {
		ns, partition = entMeta.Namespace, entMeta.Partition
	}
	if fillDefault && ns == "" {
		ns = IntentionDefaultNamespace
	}
	if ixn.SourceNS == "" {
		ixn.SourceNS = ns
	}
	if ixn.DestinationNS == "" {
		ixn.DestinationNS = ns
	}

	if ixn.SourcePartition == "" && ixn.SourcePeer == "" && ixn.SourceSamenessGroup == "" {
		ixn.SourcePartition = partition
	}
	if ixn.DestinationPartition == "" {
		ixn.DestinationPartition = partition
	}
	if fillDefault {
		ixn.setPartitions(ixn.SourcePartition, ixn.DestinationPartition)
	}
}

// setPartitions sets the partitions of the source and the destination. When
// both are the default partition, it sets them to "". Else it gives the
// default partition its name. An empty value can get the partition of a token
// or of a config entry later (ADR-0025).
func (ixn *Intention) setPartitions(source, destination string) {
	if acl.IsDefaultPartition(source) && acl.IsDefaultPartition(destination) {
		ixn.SourcePartition, ixn.DestinationPartition = "", ""
		return
	}
	ixn.DestinationPartition = acl.PartitionOrDefault(destination)
	ixn.SourcePartition = ""
	if ixn.SourcePeer == "" && ixn.SourceSamenessGroup == "" {
		ixn.SourcePartition = acl.PartitionOrDefault(source)
	}
}

// SourcePartitionOrDefault gives the partition of the source.
func (ixn *Intention) SourcePartitionOrDefault() string {
	return acl.PartitionOrDefault(ixn.SourcePartition)
}

// ValidateIntentionPartition refuses an invalid partition name in an
// intention. "" and "default" give the default partition. The wildcard is
// not valid (ADR-0025).
func ValidateIntentionPartition(partition string) error {
	return acl.ValidatePartitionName(acl.PartitionOrDefault(partition))
}
