// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMetadata gives the partition and the namespace of the target
// (ADR-0024, ADR-0025).
func (t *DiscoveryTarget) GetEnterpriseMetadata() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(t.Partition, t.Namespace)
	return &entMeta
}
