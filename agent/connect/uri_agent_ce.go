// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the partition of the agent. The CA checks
// node:write in this partition before it signs a CSR, so it must not drop
// the partition (ADR-0025).
func (id SpiffeIDAgent) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(id.Partition, "")
	return &entMeta
}

func (id SpiffeIDAgent) uriPath() string {
	return partitionPath(id.Partition) + fmt.Sprintf("/agent/client/dc/%s/id/%s", id.Datacenter, id.Agent)
}

// partitionPath gives the start of the path of a SPIFFE ID for the
// partition. It is empty for the default partition.
func partitionPath(partition string) string {
	if acl.IsDefaultPartition(partition) {
		return ""
	}
	return "/ap/" + acl.PartitionOrDefault(partition)
}
