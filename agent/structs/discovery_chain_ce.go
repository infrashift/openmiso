// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMetadata gives the namespace of the target (ADR-0024).
func (t *DiscoveryTarget) GetEnterpriseMetadata() *acl.EnterpriseMeta {
	entMeta := NewEnterpriseMetaInDefaultPartition(t.Namespace)
	return &entMeta
}
