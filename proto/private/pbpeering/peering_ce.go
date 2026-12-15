// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pbpeering

import "github.com/infrashift/openmiso/acl"

// PartitionOrDefault gives the partition of the request.
func (r *GenerateTokenRequest) PartitionOrDefault() string {
	return acl.PartitionOrDefault(r.GetPartition())
}

// PartitionOrDefault gives the partition of the peering.
func (p *Peering) PartitionOrDefault() string {
	return acl.PartitionOrDefault(p.GetPartition())
}

// PartitionOrDefault gives the partition of the trust bundle.
func (ptb *PeeringTrustBundle) PartitionOrDefault() string {
	return acl.PartitionOrDefault(ptb.GetPartition())
}
