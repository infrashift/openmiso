// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

const (
	testPeerIDDefault = "9e650110-ac74-4c5a-a6a8-9348b2bed4e9"
	testPeerIDP1      = "5ebcff30-5509-4858-8142-a8e580f1863f"
)

// peeringQuery gives the query of the peer "east" in a partition.
func peeringQuery(partition string) Query {
	return Query{Value: "east", EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(partition)}
}

// TestStore_Peering_Partition checks that two partitions can have a peering
// with the same name. Each read, list and delete uses only its partition
// (ADR-0025 batch 7e).
func TestStore_Peering_Partition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "p1"}))
	write := func(idx uint64, id, partition string) error {
		return s.PeeringWrite(idx, &pbpeering.PeeringWriteRequest{
			Peering: &pbpeering.Peering{ID: id, Name: "East", Partition: partition},
		})
	}
	require.NoError(t, write(2, testPeerIDDefault, ""))

	// A watch of the list of p1 starts before p1 has a peering.
	ws := memdb.NewWatchSet()
	_, list, err := s.PeeringList(ws, *structs.NodeEnterpriseMetaInPartition("p1"))
	require.NoError(t, err)
	require.Empty(t, list)
	require.NoError(t, write(3, testPeerIDP1, "p1"))
	require.True(t, watchFired(ws))
	require.ErrorIs(t, write(4, "1f2a7c1e-9a57-4f57-9a3c-6a1f5d1f7a10", "p9"), acl.ErrPartitionNotFound)

	ids := map[string]string{"": testPeerIDDefault, "default": testPeerIDDefault, "p1": testPeerIDP1}
	for partition, id := range ids {
		_, p, readErr := s.PeeringRead(nil, peeringQuery(partition))
		require.NoError(t, readErr)
		require.NotNil(t, p, partition)
		require.Equal(t, id, p.ID, partition)
		_, inPartition, readErr := s.PeeringList(nil, *structs.NodeEnterpriseMetaInPartition(partition))
		require.NoError(t, readErr)
		require.Len(t, inPartition, 1, partition)
		require.Equal(t, id, inPartition[0].ID, partition)
	}
	_, list, err = s.PeeringList(nil, *structs.NodeEnterpriseMetaInPartition("*"))
	require.NoError(t, err)
	require.Len(t, list, 2)

	// The trust bundle of p1 changes only the peering of p1.
	require.NoError(t, s.PeeringTrustBundleWrite(5, &pbpeering.PeeringTrustBundle{
		PeerName: "east", Partition: "p1", TrustDomain: "east.miso", RootPEMs: []string{"root"},
	}))
	_, bundle, err := s.PeeringTrustBundleRead(nil, peeringQuery(""))
	require.NoError(t, err)
	require.Nil(t, bundle)
	_, p, err := s.PeeringRead(nil, peeringQuery(""))
	require.NoError(t, err)
	require.Empty(t, p.PeerCAPems)
	for partition, want := range map[string]int{"": 0, "p1": 1, "*": 1} {
		_, bundles, listErr := s.PeeringTrustBundleList(nil, *structs.NodeEnterpriseMetaInPartition(partition))
		require.NoError(t, listErr)
		require.Len(t, bundles, want, partition)
	}

	// The delete of the peering of p1 keeps the peering of default.
	require.NoError(t, s.PeeringTrustBundleDelete(6, peeringQuery("p1")))
	require.NoError(t, s.PeeringWrite(7, &pbpeering.PeeringWriteRequest{Peering: &pbpeering.Peering{
		ID: testPeerIDP1, Name: "east", Partition: "p1",
		State: pbpeering.PeeringState_DELETING, DeletedAt: timestamppb.New(time.Now()),
	}}))
	require.NoError(t, s.PeeringDelete(8, peeringQuery("p1")))
	_, p, err = s.PeeringRead(nil, peeringQuery("p1"))
	require.NoError(t, err)
	require.Nil(t, p)
	_, p, err = s.PeeringRead(nil, peeringQuery(""))
	require.NoError(t, err)
	require.NotNil(t, p)
}

// TestStore_VirtualIPsForAllImportedServices_Partition checks that the list
// has only the imports of one partition (ADR-0025 batch 7e).
func TestStore_VirtualIPsForAllImportedServices_Partition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.SystemMetadataSet(1, &structs.SystemMetadataEntry{Key: structs.SystemMetadataVirtualIPsEnabled, Value: "true"}))
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "p1"}))
	for i, partition := range []string{"", "p1"} {
		require.NoError(t, s.EnsureRegistration(uint64(i+3), &structs.RegisterRequest{
			Node: "node1", Address: "10.0.0.1", PeerName: "east", EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(partition),
			Service: &structs.NodeService{
				Service: "web" + partition, PeerName: "east", Connect: structs.ServiceConnect{Native: true},
				EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(partition),
			},
		}))
	}
	for partition, want := range map[string][]string{"": {"web"}, "p1": {"webp1"}, "*": {"web", "webp1"}} {
		_, vips, err := s.VirtualIPsForAllImportedServices(nil, *structs.DefaultEnterpriseMetaInPartition(partition))
		require.NoError(t, err)
		names := make([]string, 0, len(vips))
		for _, vip := range vips {
			names = append(names, vip.Service.ServiceName.Name)
		}
		require.ElementsMatch(t, want, names, partition)
	}
}
