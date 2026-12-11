// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestStateStore_AssignManualVirtualIPs_SameIPs checks that an update with
// the same manual addresses does not write. Before, it increased the Raft
// index of the record and of the table.
func TestStateStore_AssignManualVirtualIPs_SameIPs(t *testing.T) {
	s := testStateStore(t)
	setVirtualIPFlags(t, s)

	psn := structs.PeeredServiceName{ServiceName: structs.ServiceName{Name: "foo", EnterpriseMeta: *acl.DefaultEnterpriseMeta()}}
	testRegisterNode(t, s, 0, "node1")
	require.NoError(t, s.EnsureService(1, "node1", &structs.NodeService{
		ID:             "foo",
		Service:        "foo",
		Port:           1111,
		Connect:        structs.ServiceConnect{Native: true},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInDefaultPartition(),
	}))

	found, _, err := s.AssignManualServiceVIPs(2, psn, []string{"7.7.7.7", "8.8.8.8"})
	require.NoError(t, err)
	require.True(t, found)
	tableIdx := s.maxIndex(partitionedIndexEntryName(tableServiceVirtualIPs, psn.ServiceName.PartitionOrDefault()))
	require.Equal(t, uint64(2), tableIdx)

	// The same addresses in another order.
	found, svcs, err := s.AssignManualServiceVIPs(3, psn, []string{"8.8.8.8", "7.7.7.7"})
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, svcs)

	vip, err := s.ServiceManualVIPs(psn)
	require.NoError(t, err)
	require.Equal(t, uint64(2), vip.ModifyIndex)
	require.Equal(t, []string{"7.7.7.7", "8.8.8.8"}, vip.ManualIPs)
	require.Equal(t, tableIdx, s.maxIndex(partitionedIndexEntryName(tableServiceVirtualIPs, psn.ServiceName.PartitionOrDefault())))

	// A new address is a change.
	found, _, err = s.AssignManualServiceVIPs(4, psn, []string{"7.7.7.7", "9.9.9.9"})
	require.NoError(t, err)
	require.True(t, found)
	vip, err = s.ServiceManualVIPs(psn)
	require.NoError(t, err)
	require.Equal(t, uint64(4), vip.ModifyIndex)
}
