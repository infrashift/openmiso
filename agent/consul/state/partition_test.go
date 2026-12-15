// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"testing"
	"time"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/types"
)

func TestStore_PartitionDefaultWithoutRow(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	for _, name := range []string{"", "default", "DEFAULT"} {
		idx, p, err := s.PartitionGet(nil, name)
		require.NoError(t, err)
		require.Equal(t, uint64(0), idx)
		require.Equal(t, structs.DefaultPartition(), p, name)
	}

	_, list, err := s.PartitionList(nil)
	require.NoError(t, err)
	require.Equal(t, []*structs.Partition{structs.DefaultPartition()}, list)

	_, p, err := s.PartitionGet(nil, "team-a")
	require.NoError(t, err)
	require.Nil(t, p)
}

func TestStore_PartitionSetGetList(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	in := &structs.Partition{Name: "Team-B", Description: "b", DisableGossip: true}
	require.NoError(t, s.PartitionSet(5, in))
	require.Equal(t, "Team-B", in.Name, "the store keeps a copy")

	require.NoError(t, s.PartitionSet(6, &structs.Partition{Name: "alpha"}))
	require.NoError(t, s.PartitionSet(7, &structs.Partition{Name: "team-b", Description: "new"}))

	idx, got, err := s.PartitionGet(nil, "TEAM-B")
	require.NoError(t, err)
	require.Equal(t, uint64(7), idx)
	require.Equal(t, "team-b", got.Name)
	require.Equal(t, "new", got.Description)
	require.False(t, got.DisableGossip, "an update replaces the definition")
	require.Equal(t, structs.RaftIndex{CreateIndex: 5, ModifyIndex: 7}, got.RaftIndex)

	_, list, err := s.PartitionList(nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	require.Equal(t, []string{"alpha", "default", "team-b"}, names)
}

func TestStore_PartitionSetInvalid(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	for _, name := range []string{"", "*", "-a", "a_b", "with space"} {
		err := s.PartitionSet(1, &structs.Partition{Name: name})
		require.ErrorIs(t, err, acl.ErrInvalidPartitionName, name)
	}

	now := time.Now()
	require.ErrorContains(t, s.PartitionSet(1, &structs.Partition{Name: "default", DeletedAt: &now}), "cannot delete")
	require.ErrorContains(t, s.PartitionSet(1, &structs.Partition{Name: "default", DisableGossip: true}), "cannot disable")
	require.ErrorContains(t, s.PartitionDelete(1, "default"), "cannot delete")
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "default", Description: "changed"}))
}

func TestStore_PartitionDeletedCannotReturn(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	now := time.Now()
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "a"}))
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "a", DeletedAt: &now}))

	later := now.Add(time.Second)
	require.NoError(t, s.PartitionSet(3, &structs.Partition{Name: "a", DeletedAt: &later}),
		"a new delete time is allowed")
	require.ErrorIs(t, s.PartitionSet(4, &structs.Partition{Name: "a"}), acl.ErrPartitionBeingDeleted)

	require.NoError(t, s.PartitionDelete(5, "a"))
	_, p, err := s.PartitionGet(nil, "a")
	require.NoError(t, err)
	require.Nil(t, p)
	require.NoError(t, s.PartitionDelete(6, "a"), "a delete of a missing partition does nothing")
}

// TestStore_PartitionDeleteNamespaces checks the namespaces of a partition
// delete (ADR-0025 step 5). The delete refuses while the partition has a
// namespace other than default. It removes the row of its default
// namespace.
func TestStore_PartitionDeleteNamespaces(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "p1"}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "default", Partition: "p1", Description: "own"}))
	require.NoError(t, s.NamespaceSet(3, &structs.Namespace{Name: "team-a", Partition: "p1"}))
	require.NoError(t, s.NamespaceSet(4, &structs.Namespace{Name: "team-a"}))

	require.ErrorContains(t, s.PartitionDelete(5, "p1"), `it has the namespace "team-a"`)
	require.NoError(t, s.NamespaceDelete(6, "p1", "team-a"))
	require.NoError(t, s.PartitionDelete(7, "p1"))

	_, all, err := s.NamespaceList(nil, acl.WildcardPartitionName)
	require.NoError(t, err)
	for _, ns := range all {
		require.NotEqual(t, "p1", ns.Partition, "no namespace row of p1 stays")
	}
	_, ns, err := s.NamespaceGet(nil, "", "team-a")
	require.NoError(t, err)
	require.NotNil(t, ns, "the namespaces of other partitions stay")
}

func TestStore_PartitionWatch(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	ws := memdb.NewWatchSet()
	_, _, err := s.PartitionGet(ws, "team-a")
	require.NoError(t, err)
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "team-a"}))
	require.True(t, watchFired(ws))
}

func TestStore_NamespacesOfEachPartition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)

	require.ErrorIs(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a", Partition: "p1"}), acl.ErrPartitionNotFound,
		"a namespace needs its partition")
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "p1"}))
	require.NoError(t, s.NamespaceSet(3, &structs.Namespace{Name: "team-a", Partition: "P1", Description: "p1"}))
	require.NoError(t, s.NamespaceSet(4, &structs.Namespace{Name: "team-a", Description: "default"}))

	_, ns, err := s.NamespaceGet(nil, "p1", "team-a")
	require.NoError(t, err)
	require.Equal(t, "p1", ns.Description)
	require.Equal(t, "p1", ns.Partition)
	_, ns, err = s.NamespaceGet(nil, "", "team-a")
	require.NoError(t, err)
	require.Equal(t, "default", ns.Description, "each partition has its own namespace with the name")

	_, ns, err = s.NamespaceGet(nil, "p1", "default")
	require.NoError(t, err)
	require.Equal(t, structs.DefaultNamespaceInPartition("p1"), ns)
	_, ns, err = s.NamespaceGet(nil, "p2", "team-a")
	require.NoError(t, err)
	require.Nil(t, ns)

	listNames := func(partition string) []string {
		_, list, listErr := s.NamespaceList(nil, partition)
		require.NoError(t, listErr)
		names := make([]string, 0, len(list))
		for _, ns := range list {
			names = append(names, acl.PartitionOrDefault(ns.Partition)+"/"+ns.Name)
		}
		return names
	}
	require.Equal(t, []string{"p1/default", "p1/team-a"}, listNames("p1"))
	require.Equal(t, []string{"default/default", "default/team-a"}, listNames(""))
	require.Equal(t, []string{"default/default", "default/team-a", "p1/default", "p1/team-a"}, listNames(acl.WildcardPartitionName))

	require.NoError(t, s.NamespaceDelete(5, "p1", "team-a"))
	_, ns, err = s.NamespaceGet(nil, "", "team-a")
	require.NoError(t, err)
	require.NotNil(t, ns, "a delete in one partition keeps the namespace of the other partition")

	now := time.Now()
	require.NoError(t, s.PartitionSet(6, &structs.Partition{Name: "p1", DeletedAt: &now}))
	require.ErrorIs(t, s.NamespaceSet(7, &structs.Namespace{Name: "team-b", Partition: "p1"}), acl.ErrPartitionBeingDeleted)
}

func TestAddTenancy(t *testing.T) {
	t.Parallel()
	key := func(partition, ns string) string {
		var b indexBuilder
		b.String("name")
		addTenancy(&b, partition, ns)
		return string(b.Bytes())
	}
	require.Equal(t, "name\x00default\x00default\x00", key("", "default"))
	require.Equal(t, "name\x00p1\x00team-a\x00", key("P1", "Team-A"))
	require.Equal(t, "name\x00p1\x00", key("p1", acl.WildcardName), "a wildcard namespace leaves out its part")
	require.Equal(t, "name\x00", key(acl.WildcardPartitionName, acl.WildcardName))
	require.Equal(t, "name\x00", key(acl.WildcardPartitionName, "team-a"),
		"a wildcard partition leaves out the namespace part too")
	require.NotEqual(t, key("p1", "team-a"), key("p2", "team-a"))
}

func TestInTenancy(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	tx := s.db.WriteTxn(1)
	defer tx.Abort()
	for _, m := range []acl.EnterpriseMeta{{}, {Partition: "p1"}, {Partition: "p1", Namespace: "team-a"}, {Partition: "p2", Namespace: "team-a"}} {
		require.NoError(t, tx.Insert(tableConfigEntries, &structs.ServiceConfigEntry{
			Kind: structs.ServiceDefaults, Name: "web-" + m.PartitionOrDefault() + "-" + m.NamespaceOrDefault(), EnterpriseMeta: m,
		}))
	}
	count := func(partition, ns string) int {
		iter, err := tx.Get(tableConfigEntries, indexID)
		require.NoError(t, err)
		n := 0
		for it := inTenancy(iter, partition, ns); it.Next() != nil; {
			n++
		}
		return n
	}
	require.Equal(t, 4, count(acl.WildcardPartitionName, acl.WildcardName))
	require.Equal(t, 2, count("p1", acl.WildcardName))
	require.Equal(t, 1, count("p1", "team-a"))
	require.Equal(t, 2, count(acl.WildcardPartitionName, "team-a"))
	require.Equal(t, 1, count("", "default"))
}

func TestKVKey_Partition(t *testing.T) {
	t.Parallel()
	a, err := indexFromIDValue(&structs.DirEntry{Key: "k", EnterpriseMeta: acl.EnterpriseMeta{Partition: "p1"}})
	require.NoError(t, err)
	b, err := indexFromIDValue(&structs.DirEntry{Key: "k", EnterpriseMeta: acl.EnterpriseMeta{Partition: "p2"}})
	require.NoError(t, err)
	require.NotEqual(t, a, b, "two partitions can have the same KV key")
	_, err = prefixIndexForIDValue(Query{Value: "k", EnterpriseMeta: acl.EnterpriseMeta{Partition: acl.WildcardPartitionName}})
	require.ErrorContains(t, err, "wildcard partition")
	require.NotEqual(t, delayKey("k", &acl.EnterpriseMeta{Partition: "p1"}), delayKey("k", &acl.EnterpriseMeta{Partition: "p2"}))
}

// TestNodeKeys_Partition writes the rows in the tables directly, so that it
// checks only the keys. TestStore_WritesInPartition checks the writes.
func TestNodeKeys_Partition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	tx := s.db.WriteTxn(1)
	for i, partition := range []string{"", "p1"} {
		require.NoError(t, tx.Insert(tableNodes, &structs.Node{
			ID: types.NodeID(fmt.Sprintf("00000000-0000-0000-0000-00000000000%d", i+1)), Node: "n1", Partition: partition,
			Address: fmt.Sprintf("10.0.0.%d", i+1), Meta: map[string]string{"k": "v"},
		}))
		require.NoError(t, tx.Insert(tableServices, &structs.ServiceNode{
			Node: "n1", ServiceID: "web", ServiceName: "web", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(partition, ""),
		}))
		require.NoError(t, tx.Insert(tableCoordinates, &structs.Coordinate{Node: "n1", Partition: partition, Coord: generateRandomCoordinate()}))
	}
	require.NoError(t, tx.Commit())

	p1 := structs.NodeEnterpriseMetaInPartition("p1")
	_, node, err := s.GetNode("n1", p1, "")
	require.NoError(t, err)
	require.Equal(t, "10.0.0.2", node.Address)
	_, node, err = s.GetNode("n1", nil, "")
	require.NoError(t, err)
	require.Equal(t, "10.0.0.1", node.Address)
	_, node, err = s.GetNodeID("00000000-0000-0000-0000-000000000001", p1, "")
	require.NoError(t, err)
	require.Nil(t, node, "a query for a node ID finds only the nodes of its partition")

	_, nodes, err := s.Nodes(nil, p1, "")
	require.NoError(t, err)
	require.Len(t, nodes, 1)
	_, nodes, err = s.Nodes(nil, structs.NodeEnterpriseMetaInPartition(acl.WildcardPartitionName), "")
	require.NoError(t, err)
	require.Len(t, nodes, 2, "the wildcard partition lists the nodes of each partition")
	_, nodes, err = s.NodesByMeta(nil, map[string]string{"k": "v"}, p1, "")
	require.NoError(t, err)
	require.Len(t, nodes, 1)

	_, services, err := s.NodeServices(nil, "n1", p1, "")
	require.NoError(t, err)
	require.Equal(t, "p1", services.Node.Partition)
	_, coords, err := s.Coordinate(nil, "n1", p1)
	require.NoError(t, err)
	require.Len(t, coords, 1)
	_, all, err := s.Coordinates(nil, p1)
	require.NoError(t, err)
	require.Len(t, all, 1)

	require.NoError(t, s.DeleteNode(2, "n1", p1, ""))
	_, node, err = s.GetNode("n1", nil, "")
	require.NoError(t, err)
	require.NotNil(t, node, "a node delete in one partition keeps the node of the other partition")
	_, services, err = s.NodeServices(nil, "n1", nil, "")
	require.NoError(t, err)
	require.Len(t, services.Services, 1)
	_, coords, err = s.Coordinate(nil, "n1", nil)
	require.NoError(t, err)
	require.Len(t, coords, 1)

	_, _, err = s.GetNode("n1", structs.NodeEnterpriseMetaInPartition(acl.WildcardPartitionName), "")
	require.ErrorContains(t, err, errNodeKeyWildcardPartition.Error())
}

func TestStore_WritesInPartition(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	register := func(idx uint64, partition, svcPartition string) error {
		return s.EnsureRegistration(idx, &structs.RegisterRequest{
			Node: "n1", Address: "10.0.0.1", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(partition, ""),
			Service: &structs.NodeService{ID: "web", Service: "web", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(svcPartition, "")},
			Check:   &structs.HealthCheck{Node: "n1", CheckID: "c1", Name: "c1", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(partition, "")},
		})
	}

	require.ErrorIs(t, register(1, "p1", "p1"), acl.ErrPartitionNotFound, "a write needs its partition")
	require.ErrorIs(t, s.EnsureNode(1, &structs.Node{Node: "n1", Address: "10.0.0.1", Partition: "p1"}), acl.ErrPartitionNotFound)
	require.ErrorIs(t, s.KVSSet(1, &structs.DirEntry{Key: "k", Value: []byte("p1"), EnterpriseMeta: p1}), acl.ErrPartitionNotFound)

	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "p1"}))
	require.ErrorContains(t, register(3, "p1", ""), "does not match node partition")
	require.NoError(t, register(4, "p1", "p1"))
	require.NoError(t, register(5, "", ""))
	require.NoError(t, s.KVSSet(6, &structs.DirEntry{Key: "k", Value: []byte("p1"), EnterpriseMeta: p1}))
	require.NoError(t, s.KVSSet(7, &structs.DirEntry{Key: "k", Value: []byte("default")}))
	require.NoError(t, s.NamespaceSet(8, &structs.Namespace{Name: "team-a", Partition: "p1"}))
	require.ErrorIs(t, s.KVSSet(9, &structs.DirEntry{Key: "k", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("p1", "team-b")}),
		acl.ErrNamespaceNotFound)

	_, nodes, err := s.ServiceNodes(nil, "web", &p1, "")
	require.NoError(t, err)
	require.Len(t, nodes, 1, "each partition has its own instance of web on its own node n1")
	require.Equal(t, "p1", nodes[0].PartitionOrDefault())
	_, checks, err := s.NodeChecks(nil, "n1", &p1, "")
	require.NoError(t, err)
	require.Len(t, checks, 1)
	_, entry, err := s.KVSGet(nil, "k", &p1)
	require.NoError(t, err)
	require.Equal(t, "p1", string(entry.Value))
	_, entry, err = s.KVSGet(nil, "k", nil)
	require.NoError(t, err)
	require.Equal(t, "default", string(entry.Value), "two partitions can have the same KV key")

	now := time.Now()
	require.NoError(t, s.PartitionSet(10, &structs.Partition{Name: "p1", DeletedAt: &now}))
	require.ErrorIs(t, register(11, "p1", "p1"), acl.ErrPartitionBeingDeleted)
	require.ErrorIs(t, s.KVSSet(11, &structs.DirEntry{Key: "k2", EnterpriseMeta: p1}), acl.ErrPartitionBeingDeleted)
}

func TestEventSubjectService_Tenancy(t *testing.T) {
	t.Parallel()
	subject := func(partition, ns, peer string) string {
		return EventSubjectService{Key: "Web", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(partition, ns), PeerName: peer}.String()
	}
	require.Equal(t, "web", subject("", "", ""), "the default partition and namespace keep the old form")
	require.Equal(t, "web", subject("Default", "default", ""))
	require.Equal(t, "peer1/web", subject("", "", "peer1"))
	require.Equal(t, "default/team-a/web", subject("", "team-a", ""))
	require.Equal(t, "p1/default/web", subject("p1", "", ""))
	require.Equal(t, "peer1/p1/team-a/web", subject("p1", "team-a", "peer1"))

	override := EventSubjectService{Key: "web", overrideKey: "api", overrideNamespace: "team-b", overridePartition: "p2"}
	require.Equal(t, "p2/team-b/api", override.String())
}

func TestStore_PartitionACLLinks(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.PartitionSet(1, &structs.Partition{Name: "p1"}))
	require.NoError(t, s.PartitionSet(2, &structs.Partition{Name: "p2"}))
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	p2 := acl.NewEnterpriseMetaWithPartition("p2", "")

	defaultID, p1ID, p2ID := testUUID(), testUUID(), testUUID()
	require.NoError(t, s.ACLPolicySet(3, &structs.ACLPolicy{ID: defaultID, Name: "ops", Rules: `node_prefix "" { policy = "read" }`}))
	require.NoError(t, s.ACLPolicySet(4, &structs.ACLPolicy{ID: p1ID, Name: "ops", Rules: `node_prefix "" { policy = "write" }`, EnterpriseMeta: p1}))
	require.NoError(t, s.ACLPolicySet(5, &structs.ACLPolicy{ID: p2ID, Name: "ops", Rules: `node_prefix "" { policy = "write" }`, EnterpriseMeta: p2}))
	require.ErrorIs(t, s.ACLPolicySet(6, &structs.ACLPolicy{ID: testUUID(), Name: "x", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("p3", "")}),
		acl.ErrPartitionNotFound)

	_, p, err := s.ACLPolicyGetByName(nil, "ops", &p1)
	require.NoError(t, err)
	require.Equal(t, p1ID, p.ID, "each partition has its own policy names")
	_, p, err = s.ACLPolicyGetByID(nil, p1ID, &p2)
	require.NoError(t, err)
	require.Nil(t, p, "a read by ID in p2 does not find a policy of p1")

	require.NoError(t, s.ACLTokenSet(7, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), EnterpriseMeta: p1,
		Policies: []structs.ACLTokenPolicyLink{{ID: p1ID}},
	}))
	for _, id := range []string{defaultID, p2ID} {
		err = s.ACLTokenSet(8, &structs.ACLToken{
			AccessorID: testUUID(), SecretID: testUUID(), EnterpriseMeta: p1,
			Policies: []structs.ACLTokenPolicyLink{{ID: id}},
		})
		require.ErrorContains(t, err, "no such policy", "a token in p1 links only the policies of p1")
	}
	err = s.ACLTokenSet(9, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(),
		Policies: []structs.ACLTokenPolicyLink{{ID: p1ID}},
	})
	require.ErrorContains(t, err, "no such policy", "a token in default cannot link a policy of p1")
}
