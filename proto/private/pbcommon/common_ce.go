// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pbcommon

import "github.com/infrashift/openmiso/acl"

// DefaultEnterpriseMeta is the protobuf form of the default namespace.
// semscope: allow(NASA-P10-06) the tests compare messages with this value
var DefaultEnterpriseMeta = &EnterpriseMeta{} //nolint:gochecknoglobals // the tests compare messages with this value

// NewEnterpriseMetaFromStructs gives the protobuf form of m. A default value
// is "", so the form of an object in the default namespace of the default
// partition does not change (ADR-0024, ADR-0025).
func NewEnterpriseMetaFromStructs(m acl.EnterpriseMeta) *EnterpriseMeta {
	return &EnterpriseMeta{Partition: m.PartitionOrEmpty(), Namespace: m.NamespaceOrEmpty()}
}

// EnterpriseMetaToStructs copies the partition and the namespace of s into
// t.
func EnterpriseMetaToStructs(s *EnterpriseMeta, t *acl.EnterpriseMeta) {
	if s == nil || t == nil {
		return
	}
	t.Partition = acl.NormalizePartition(s.Partition)
	t.Namespace = acl.NormalizeNamespace(s.Namespace)
}

// EnterpriseMetaFromStructs copies the partition and the namespace of t into
// s.
func EnterpriseMetaFromStructs(t *acl.EnterpriseMeta, s *EnterpriseMeta) {
	if s == nil || t == nil {
		return
	}
	s.Partition = t.PartitionOrEmpty()
	s.Namespace = t.NamespaceOrEmpty()
}
