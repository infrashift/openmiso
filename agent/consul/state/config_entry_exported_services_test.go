// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// toPartitions gives one consumer for each partition.
func toPartitions(names ...string) []structs.ServiceConsumer {
	out := make([]structs.ServiceConsumer, 0, len(names))
	for _, name := range names {
		out = append(out, structs.ServiceConsumer{Partition: name})
	}
	return out
}

// TestExportedToPartition checks the precedence of the exports and the
// names that an export does not include (ADR-0025 batch 7c).
func TestExportedToPartition(t *testing.T) {
	t.Parallel()
	exports := []structs.ExportedService{
		{Name: "web", Consumers: toPartitions("p3")},
		{Name: "*", Consumers: toPartitions("p2")},
		{Name: "api", Namespace: "team-a", Consumers: toPartitions("default")},
		{Name: "peered", Consumers: []structs.ServiceConsumer{{Peer: "p2"}}},
	}
	cases := map[string]struct {
		service, ns, consumer string
		want                  bool
	}{
		"exact":                        {"web", "", "p3", true},
		"exact, other case":            {"web", "default", "P3", true},
		"exact before the wildcard":    {"web", "", "p2", false},
		"proxy uses the exact export":  {"web-sidecar-proxy", "", "p2", false},
		"proxy of an exported service": {"web-sidecar-proxy", "", "p3", true},
		"wildcard service":             {"db", "", "p2", true},
		"wildcard in other namespace":  {"db", "team-a", "p2", false},
		"default is the consumer":      {"api", "team-a", "", true},
		"not a consumer":               {"api", "team-a", "p2", false},
		"a peer is not a partition":    {"peered", "", "p2", false},
		"a peer is not default":        {"peered", "", "", false},
		"the service of the servers":   {structs.ConsulServiceName, "", "p2", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, exportedToPartition(exports, tc.service, tc.ns, tc.consumer))
		})
	}
	everything := []structs.ExportedService{{Name: "*", Namespace: "*", Consumers: toPartitions("p2")}}
	require.True(t, exportedToPartition(everything, "api", "team-a", "p2"))
	require.False(t, exportedToPartition(everything, structs.ConsulServiceName, "", "p2"))
}

// TestStore_ExportedToPartition checks the exports of a service and of a
// node, before and after the delete of the entry (ADR-0025 batch 7c).
func TestStore_ExportedToPartition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	for i, name := range []string{"p1", "p2"} {
		require.NoError(t, s.PartitionSet(uint64(i+1), &structs.Partition{Name: name}))
	}
	p1 := structs.DefaultEnterpriseMetaInPartition("p1")
	for i, node := range []struct{ name, service string }{{"n1", "web"}, {"n2", "db"}} {
		require.NoError(t, s.EnsureRegistration(uint64(i+3), &structs.RegisterRequest{
			Node: node.name, Address: "127.0.0.1", EnterpriseMeta: *p1,
			Service: &structs.NodeService{ID: node.service, Service: node.service, EnterpriseMeta: *p1},
		}))
	}
	check := func(wantService, wantNode bool) {
		t.Helper()
		ok, err := s.ServiceExportedToPartition("p1", "", "web", "p2")
		require.NoError(t, err)
		require.Equal(t, wantService, ok)
		ok, err = s.NodeExportedToPartition("p1", "n1", "p2")
		require.NoError(t, err)
		require.Equal(t, wantNode, ok)
	}
	check(false, false)

	entry := &structs.ExportedServicesConfigEntry{Name: "p1", Services: []structs.ExportedService{{Name: "web", Consumers: toPartitions("p2")}}}
	require.NoError(t, entry.Normalize())
	require.NoError(t, s.EnsureConfigEntry(10, entry))
	check(true, true)

	for _, tc := range []struct{ partition, node, consumer string }{
		{"p1", "n2", "p2"}, {"p1", "missing", "p2"}, {"p1", "n1", ""}, {"", "n1", "p2"}, {"p2", "n1", "p1"},
	} {
		ok, err := s.NodeExportedToPartition(tc.partition, tc.node, tc.consumer)
		require.NoError(t, err)
		require.False(t, ok, tc)
	}

	require.NoError(t, s.DeleteConfigEntry(11, structs.ExportedServices, "p1", p1))
	check(false, false)
}

// TestExportChangeSecretIDs checks that a change of the exports closes the
// subscriptions of the old and the new consumer partitions (ADR-0025 batch
// 7c).
func TestExportChangeSecretIDs(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	for i, name := range []string{"p1", "p2", "p3", "p4"} {
		require.NoError(t, s.PartitionSet(uint64(i+1), &structs.Partition{Name: name}))
	}
	setup := s.db.WriteTxn(10)
	for i, partition := range []string{"default", "p2", "p3", "p4"} {
		id := newSecretIDs(i + 1)[0]
		token := &structs.ACLToken{AccessorID: id, SecretID: id}
		token.EnterpriseMeta = *structs.DefaultEnterpriseMetaInPartition(partition)
		require.NoError(t, aclTokenSetTxn(setup, setup.Index, token, ACLTokenSetOptions{}))
	}
	setup.Txn.Commit()

	apply := func(idx uint64, consumers ...string) []string {
		t.Helper()
		entry := &structs.ExportedServicesConfigEntry{Name: "p1", Services: []structs.ExportedService{{Name: "web", Consumers: toPartitions(consumers...)}}}
		require.NoError(t, entry.Normalize())
		tx := s.db.WriteTxn(idx)
		require.NoError(t, ensureConfigEntryTxn(tx, idx, false, entry))
		var ids []string
		for _, change := range tx.Changes() {
			got, err := aclChangeSecretIDs(tx, change)
			require.NoError(t, err)
			ids = append(ids, got...)
		}
		tx.Txn.Commit()
		return ids
	}
	require.ElementsMatch(t, newSecretIDs(2), apply(20, "p2"))
	require.ElementsMatch(t, newSecretIDs(2, 3), apply(21, "p3"), "the old and the new consumer")
	require.ElementsMatch(t, append(newSecretIDs(1, 3), ""), apply(22, "default"), "a subscription with no token is in default")
}
