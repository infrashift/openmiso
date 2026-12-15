// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

// TestUpstream_DestinationIDIn_Partitions checks the partition of an
// upstream destination (ADR-0025 step 7).
func TestUpstream_DestinationIDIn_Partitions(t *testing.T) {
	t.Parallel()
	local := acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	cases := map[string]struct {
		upstream             Upstream
		partition, namespace string
	}{
		"empty values":       {Upstream{DestinationName: "db"}, "p1", "team-a"},
		"other partition":    {Upstream{DestinationName: "db", DestinationPartition: "p2"}, "p2", "team-a"},
		"explicit default":   {Upstream{DestinationName: "db", DestinationPartition: "default", DestinationNamespace: "default"}, "default", "default"},
		"explicit namespace": {Upstream{DestinationName: "db", DestinationNamespace: "team-b"}, "p1", "team-b"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			psn := tc.upstream.DestinationIDIn(&local)
			require.Equal(t, tc.partition, psn.ServiceName.PartitionOrDefault())
			require.Equal(t, tc.namespace, psn.ServiceName.NamespaceOrDefault())
		})
	}
	up := Upstream{DestinationName: "db", DestinationPartition: "p2", DestinationNamespace: "team-b"}
	require.Equal(t, "p2/team-b/db", up.String()[:len("p2/team-b/db")])
}

// TestDiscoveryChainRequest_EnterpriseMeta_Partitions checks that the chain
// request keeps the partition (ADR-0025 step 7).
func TestDiscoveryChainRequest_EnterpriseMeta_Partitions(t *testing.T) {
	t.Parallel()
	var req DiscoveryChainRequest
	meta := acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	req.WithEnterpriseMeta(&meta)
	got := req.GetEnterpriseMeta()
	require.Equal(t, "p1", got.PartitionOrDefault())
	require.Equal(t, "team-a", got.NamespaceOrDefault())

	target := DiscoveryTarget{Service: "db", Namespace: "team-a", Partition: "p2"}
	require.Equal(t, "p2", target.GetEnterpriseMetadata().PartitionOrDefault())

	parent := acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	redirect := ServiceResolverRedirect{Service: "db"}
	require.Equal(t, "p1", redirect.GetEnterpriseMeta(&parent).PartitionOrDefault(), "an empty partition is the partition of the entry")
	redirect.Partition = "p3"
	require.Equal(t, "p3", redirect.GetEnterpriseMeta(&parent).PartitionOrDefault())
}
