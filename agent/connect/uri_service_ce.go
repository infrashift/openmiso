// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the partition and the namespace of the SPIFFE ID.
// The CA checks service:write in them before it signs a CSR, so it must not
// drop them (ADR-0024, ADR-0025).
func (id SpiffeIDService) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(id.Partition, acl.NormalizeNamespace(id.Namespace))
	return &entMeta
}

// PartitionOrDefault gives the partition of the service in lowercase, or
// "default" when it is empty.
func (id SpiffeIDService) PartitionOrDefault() string {
	return acl.PartitionOrDefault(id.Partition)
}
