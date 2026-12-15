// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pbcommon

import "github.com/infrashift/openmiso/acl"

// DefaultEnterpriseMeta is the protobuf form of the default namespace.
// semscope: allow(NASA-P10-06) the tests compare messages with this value
var DefaultEnterpriseMeta = &EnterpriseMeta{} //nolint:gochecknoglobals // the tests compare messages with this value

// NewEnterpriseMetaFromStructs gives the protobuf form of m. OpenMiso has
// only the default partition, so the form has only the namespace
// (ADR-0024).
func NewEnterpriseMetaFromStructs(m acl.EnterpriseMeta) *EnterpriseMeta {
	return &EnterpriseMeta{Namespace: m.NamespaceOrEmpty()}
}

// EnterpriseMetaToStructs copies the namespace of s into t.
func EnterpriseMetaToStructs(s *EnterpriseMeta, t *acl.EnterpriseMeta) {
	if s == nil || t == nil {
		return
	}
	t.Namespace = acl.NormalizeNamespace(s.Namespace)
}

// EnterpriseMetaFromStructs copies the namespace of t into s.
func EnterpriseMetaFromStructs(t *acl.EnterpriseMeta, s *EnterpriseMeta) {
	if s == nil || t == nil {
		return
	}
	s.Namespace = t.NamespaceOrEmpty()
}
