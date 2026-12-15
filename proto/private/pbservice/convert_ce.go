// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pbservice

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/proto/private/pbcommon"
)

// EnterpriseMetaToStructs gives the partition and the namespace of s
// (ADR-0024, ADR-0025).
func EnterpriseMetaToStructs(s *pbcommon.EnterpriseMeta) acl.EnterpriseMeta {
	var t acl.EnterpriseMeta
	pbcommon.EnterpriseMetaToStructs(s, &t)
	return t
}

// NewEnterpriseMetaFromStructs gives the protobuf form of t.
func NewEnterpriseMetaFromStructs(t acl.EnterpriseMeta) *pbcommon.EnterpriseMeta {
	return pbcommon.NewEnterpriseMetaFromStructs(t)
}
