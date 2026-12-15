// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package aclfilter

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// ReadablePeerings gives the peerings that the authorizer can read. The
// check uses the partition of each peering, because a list with the wildcard
// partition has peerings of all partitions (ADR-0025).
func ReadablePeerings(authz acl.Authorizer, peerings []*pbpeering.Peering) []*pbpeering.Peering {
	readable := make([]*pbpeering.Peering, 0, len(peerings))
	for _, p := range peerings {
		ctx := acl.AuthorizerContext{Partition: acl.NormalizePartition(p.Partition)}
		if authz.PeeringRead(&ctx) == acl.Allow {
			readable = append(readable, p)
		}
	}
	return readable
}
