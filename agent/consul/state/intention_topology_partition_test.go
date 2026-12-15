// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// topologyNames gives the upstreams or the downstreams of target as
// "partition/name".
func topologyNames(t *testing.T, s *Store, ws memdb.WatchSet, target structs.ServiceName, downstreams bool) []string {
	t.Helper()
	_, services, err := s.IntentionTopology(ws, target, downstreams, acl.Allow, structs.IntentionTargetService)
	require.NoError(t, err)
	names := make([]string, 0, len(services))
	for _, sn := range services {
		names = append(names, sn.PartitionOrDefault()+"/"+sn.Name)
	}
	return names
}

// TestStore_IntentionTopology_Partition checks that the upstreams of a
// service are in its partition, or that their partition exports them to it
// (ADR-0025 batch 7d-3).
func TestStore_IntentionTopology_Partition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	idx := uint64(1)
	next := func() uint64 { idx++; return idx }
	for _, partition := range []string{"", "p1", "p2"} {
		if partition != "" {
			require.NoError(t, s.PartitionSet(next(), &structs.Partition{Name: partition}))
		}
		meta := *structs.DefaultEnterpriseMetaInPartition(partition)
		node := &structs.Node{Node: "node1", Address: "127.0.0.1", Partition: partition}
		require.NoError(t, s.EnsureNode(next(), node))
		for _, name := range []string{"web", "db"} {
			svc := &structs.NodeService{ID: name, Service: name, EnterpriseMeta: meta}
			require.NoError(t, s.EnsureService(next(), "node1", svc))
		}
	}
	web := func(partition string) structs.ServiceName {
		return structs.NewServiceName("web", structs.DefaultEnterpriseMetaInPartition(partition))
	}
	db := structs.NewServiceName("db", structs.DefaultEnterpriseMetaInPartition("p1"))

	ws := memdb.NewWatchSet()
	require.Equal(t, []string{"p2/db"}, topologyNames(t, s, ws, web("p2"), false))
	require.Equal(t, []string{"default/db"}, topologyNames(t, s, nil, web(""), false))
	require.Equal(t, []string{"p1/web"}, topologyNames(t, s, nil, db, true))

	// p1 exports db to p2 only.
	require.NoError(t, s.EnsureConfigEntry(next(), &structs.ExportedServicesConfigEntry{
		Name: "p1", EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition("p1"),
		Services: []structs.ExportedService{{Name: "db", Consumers: []structs.ServiceConsumer{{Partition: "p2"}}}},
	}))
	require.True(t, watchFired(ws), "an export to p2 changes the upstreams of p2/web")
	ws = memdb.NewWatchSet()
	require.ElementsMatch(t, []string{"p2/db", "p1/db"}, topologyNames(t, s, ws, web("p2"), false))
	require.Equal(t, []string{"default/db"}, topologyNames(t, s, nil, web(""), false))
	require.ElementsMatch(t, []string{"p1/web", "p2/web", "p2/db"}, topologyNames(t, s, nil, db, true))

	// An intention can still refuse an exported service.
	deny := &structs.SourceIntention{Name: "web", Action: structs.IntentionActionDeny}
	deny.Partition = "p2"
	entry := &structs.ServiceIntentionsConfigEntry{
		Kind: structs.ServiceIntentions, Name: "db",
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition("p1"), Sources: []*structs.SourceIntention{deny},
	}
	require.NoError(t, entry.Normalize())
	require.NoError(t, s.EnsureConfigEntry(next(), entry))
	require.Equal(t, []string{"p2/db"}, topologyNames(t, s, nil, web("p2"), false))
	require.NoError(t, s.DeleteConfigEntry(next(), structs.ServiceIntentions, "db", &entry.EnterpriseMeta))

	require.NoError(t, s.DeleteConfigEntry(next(), structs.ExportedServices, "p1", structs.DefaultEnterpriseMetaInPartition("p1")))
	require.True(t, watchFired(ws), "the end of the export changes the upstreams of p2/web")
	require.Equal(t, []string{"p2/db"}, topologyNames(t, s, nil, web("p2"), false))
}
