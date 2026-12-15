// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// EnterpriseMeta is the namespace of a service definition or of a check
// definition (ADR-0024).
type EnterpriseMeta struct {
	Namespace *string `mapstructure:"namespace"`
}

// ToStructs gives the namespace in its normal form. An empty namespace is
// the namespace default.
func (m *EnterpriseMeta) ToStructs() acl.EnterpriseMeta {
	meta := *structs.DefaultEnterpriseMetaInDefaultPartition()
	if m != nil && m.Namespace != nil {
		meta.Namespace = acl.NormalizeNamespace(*m.Namespace)
	}
	return meta
}

// validateDefinitionNamespace refuses an invalid namespace name in a
// service or a check definition. The servers check that the namespace
// exists when the agent syncs the definition (ADR-0024).
func validateDefinitionNamespace(meta *acl.EnterpriseMeta) error {
	ns := meta.NamespaceOrEmpty()
	if ns == "" {
		return nil
	}
	return acl.ValidateNamespaceName(ns)
}
