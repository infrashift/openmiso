// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the partition of the mesh gateway. The CA checks
// mesh:write in this partition before it signs a CSR, so it must not drop
// the partition (ADR-0025).
func (id SpiffeIDMeshGateway) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(id.Partition, "")
	return &entMeta
}

func (id SpiffeIDMeshGateway) uriPath() string {
	return partitionPath(id.Partition) + fmt.Sprintf("/gateway/mesh/dc/%s", id.Datacenter)
}
