// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func (nst *nodeServiceTuple) nodeTuple() nodeTuple {
	return nodeTuple{
		Node:      strings.ToLower(nst.Node),
		Partition: acl.NormalizePartition(nst.EntMeta.PartitionOrEmpty()),
		PeerName:  nst.PeerName,
	}
}

func newNodeTupleFromNode(node *structs.Node) nodeTuple {
	return nodeTuple{
		Node:      strings.ToLower(node.Node),
		Partition: acl.NormalizePartition(node.Partition),
		PeerName:  node.PeerName,
	}
}

func newNodeTupleFromHealthCheck(hc *structs.HealthCheck) nodeTuple {
	return nodeTuple{
		Node:      strings.ToLower(hc.Node),
		Partition: acl.NormalizePartition(hc.PartitionOrEmpty()),
		PeerName:  hc.PeerName,
	}
}

// String satisfies the stream.Subject interface.
// The event publisher keys its buffers by this string, so the string has
// the partition and the namespace. Without them, a subscriber to a service
// gets the events of each service with the name in another partition or
// namespace (ADR-0024, ADR-0025). A service in the default partition and
// the default namespace keeps the old form.
func (s EventSubjectService) String() string {
	key := s.Key
	if v := s.overrideKey; v != "" {
		key = v
	}
	partition := s.EnterpriseMeta.PartitionOrDefault()
	if v := s.overridePartition; v != "" {
		partition = v
	}
	ns := s.EnterpriseMeta.NamespaceOrDefault()
	if v := s.overrideNamespace; v != "" {
		ns = v
	}
	key = strings.ToLower(key)
	if !acl.IsDefaultPartition(partition) || !strings.EqualFold(ns, acl.DefaultNamespaceName) {
		key = strings.ToLower(acl.PartitionOrDefault(partition)) + "/" + strings.ToLower(ns) + "/" + key
	}

	if s.PeerName == "" {
		return key
	}
	return s.PeerName + "/" + key
}
