// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"strings"

	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the namespace of the SPIFFE ID in the default
// partition. The CA checks service:write in this namespace before it signs
// a CSR, so it must not drop the namespace (ADR-0024).
func (id SpiffeIDService) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition("", acl.NormalizeNamespace(id.Namespace))
	return &entMeta
}

// PartitionOrDefault breaks from CE's pattern of returning empty strings.
// Although CE has no support for partitions, it still needs to be able to
// handle exportedPartition from peered Consul Enterprise clusters in order
// to generate the correct SpiffeID.
func (id SpiffeIDService) PartitionOrDefault() string {
	if id.Partition == "" {
		return "default"
	}

	return strings.ToLower(id.Partition)
}
