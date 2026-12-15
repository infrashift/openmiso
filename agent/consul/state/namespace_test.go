// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"testing"
	"time"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func TestStore_NamespaceDefaultWithoutRow(t *testing.T) {
	s := testStateStore(t)

	for _, name := range []string{"", "default", "DEFAULT"} {
		idx, ns, err := s.NamespaceGet(nil, "", name)
		require.NoError(t, err)
		require.Equal(t, uint64(0), idx)
		require.Equal(t, structs.DefaultNamespace(), ns, name)
	}

	_, list, err := s.NamespaceList(nil, "")
	require.NoError(t, err)
	require.Equal(t, []*structs.Namespace{structs.DefaultNamespace()}, list)

	_, ns, err := s.NamespaceGet(nil, "", "team-a")
	require.NoError(t, err)
	require.Nil(t, ns)
}

func TestStore_NamespaceSetGetList(t *testing.T) {
	s := testStateStore(t)

	in := &structs.Namespace{Name: "Team-B", Description: "b", Meta: map[string]string{"k": "v"}}
	require.NoError(t, s.NamespaceSet(5, in))
	require.Equal(t, "Team-B", in.Name, "the store keeps a copy")

	require.NoError(t, s.NamespaceSet(6, &structs.Namespace{Name: "alpha"}))
	require.NoError(t, s.NamespaceSet(7, &structs.Namespace{Name: "team-b", Description: "new"}))

	idx, got, err := s.NamespaceGet(nil, "", "TEAM-B")
	require.NoError(t, err)
	require.Equal(t, uint64(7), idx)
	require.Equal(t, "team-b", got.Name)
	require.Equal(t, "new", got.Description)
	require.Nil(t, got.Meta, "an update replaces the definition")
	require.Equal(t, structs.RaftIndex{CreateIndex: 5, ModifyIndex: 7}, got.RaftIndex)

	_, list, err := s.NamespaceList(nil, "")
	require.NoError(t, err)
	names := make([]string, 0, len(list))
	for _, ns := range list {
		names = append(names, ns.Name)
	}
	require.Equal(t, []string{"alpha", "default", "team-b"}, names)
}

func TestStore_NamespaceSetInvalid(t *testing.T) {
	s := testStateStore(t)

	for _, name := range []string{"", "*", "-a", "a_b", "with space"} {
		err := s.NamespaceSet(1, &structs.Namespace{Name: name})
		require.ErrorIs(t, err, acl.ErrInvalidNamespaceName, name)
	}

	now := time.Now()
	err := s.NamespaceSet(1, &structs.Namespace{Name: "default", DeletedAt: &now})
	require.ErrorContains(t, err, "cannot delete")
}

func TestStore_NamespaceDeletedCannotReturn(t *testing.T) {
	s := testStateStore(t)
	now := time.Now()

	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "gone"}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "gone", DeletedAt: &now}))

	err := s.NamespaceSet(3, &structs.Namespace{Name: "gone"})
	require.ErrorIs(t, err, acl.ErrNamespaceBeingDeleted)

	_, got, err := s.NamespaceGet(nil, "", "gone")
	require.NoError(t, err)
	require.True(t, got.IsDeleted(), "a read of a namespace with a delete request still works")
}

func TestStore_NamespaceDelete(t *testing.T) {
	s := testStateStore(t)

	require.ErrorContains(t, s.NamespaceDelete(1, "", "default"), "cannot delete")
	require.ErrorContains(t, s.NamespaceDelete(1, "", ""), "cannot delete")
	require.NoError(t, s.NamespaceDelete(1, "", "missing"))

	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "temp"}))
	ws := memdb.NewWatchSet()
	_, _, err := s.NamespaceGet(ws, "", "temp")
	require.NoError(t, err)

	require.NoError(t, s.NamespaceDelete(3, "", "TEMP"))
	require.True(t, watchFired(ws))

	idx, got, err := s.NamespaceGet(nil, "", "temp")
	require.NoError(t, err)
	require.Nil(t, got)
	require.Equal(t, uint64(3), idx)
}

func TestStore_NamespaceWriteCheck(t *testing.T) {
	s := testStateStore(t)
	now := time.Now()
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "live"}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "dying"}))
	require.NoError(t, s.NamespaceSet(3, &structs.Namespace{Name: "dying", DeletedAt: &now}))

	cases := map[string]error{
		"":        nil,
		"default": nil,
		"live":    nil,
		"LIVE":    nil,
		"missing": acl.ErrNamespaceNotFound,
		"dying":   acl.ErrNamespaceBeingDeleted,
		"*":       acl.ErrInvalidNamespaceName,
	}
	tx := s.db.ReadTxn()
	defer tx.Abort()
	for name, want := range cases {
		err := namespaceWriteCheckTxn(tx, &acl.EnterpriseMeta{Namespace: name})
		if want == nil {
			require.NoError(t, err, name)
			continue
		}
		require.True(t, errors.Is(err, want), "%s: %v", name, err)
	}
	require.NoError(t, namespaceWriteCheckTxn(tx, nil))
}

func TestStore_NamespaceRegisterCheck(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "live"}))

	req := &structs.RegisterRequest{
		Node:    "n1",
		Address: "127.0.0.1",
		Service: &structs.NodeService{
			ID:             "web",
			Service:        "web",
			EnterpriseMeta: acl.EnterpriseMeta{Namespace: "live"},
		},
	}
	_, err := s.ValidateRegisterRequest(req)
	require.NoError(t, err)

	req.Service.Namespace = "missing"
	_, err = s.ValidateRegisterRequest(req)
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)
	require.ErrorIs(t, s.EnsureRegistration(2, req), acl.ErrNamespaceNotFound)
}

func TestStore_NamespaceSnapshotRestore(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(4, &structs.Namespace{Name: "a"}))
	require.NoError(t, s.NamespaceSet(5, &structs.Namespace{Name: "default", Description: "changed"}))

	snap := s.Snapshot()
	defer snap.Close()
	rows, err := snap.Namespaces()
	require.NoError(t, err)
	require.Len(t, rows, 2)

	s2 := testStateStore(t)
	restore := s2.Restore()
	for _, ns := range rows {
		require.NoError(t, restore.Namespace(ns))
	}
	require.NoError(t, restore.Commit())

	idx, list, err := s2.NamespaceList(nil, "")
	require.NoError(t, err)
	require.Equal(t, uint64(5), idx)
	require.Len(t, list, 2)
	require.Equal(t, "changed", list[1].Description)
}

// testNamespacedCatalog writes the node n1 and a node check. It also writes
// the service "web" (ID web1) and a service check in the namespaces default
// and team-a.
func testNamespacedCatalog(t *testing.T) *Store {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, s.EnsureNode(2, &structs.Node{Node: "n1", Address: "127.0.0.1"}))
	require.NoError(t, s.EnsureCheck(3, &structs.HealthCheck{
		Node: "n1", CheckID: "serf", Status: "passing",
	}))
	for i, ns := range []string{"", "team-a"} {
		meta := acl.EnterpriseMeta{Namespace: ns}
		idx := uint64(4 + 2*i)
		require.NoError(t, s.EnsureService(idx, "n1", &structs.NodeService{
			ID: "web1", Service: "web", Port: 8080 + i, EnterpriseMeta: meta,
		}))
		require.NoError(t, s.EnsureCheck(idx+1, &structs.HealthCheck{
			Node: "n1", CheckID: "web-check", ServiceID: "web1", ServiceName: "web",
			Status: "passing", EnterpriseMeta: meta,
		}))
	}
	return s
}

func TestStore_NamespaceCatalogKeys(t *testing.T) {
	s := testNamespacedCatalog(t)
	teamA := &acl.EnterpriseMeta{Namespace: "team-a"}

	_, def, err := s.ServiceNodes(nil, "web", nil, "")
	require.NoError(t, err)
	require.Len(t, def, 1)
	require.Equal(t, 8080, def[0].ServicePort)

	_, inA, err := s.ServiceNodes(nil, "web", teamA, "")
	require.NoError(t, err)
	require.Len(t, inA, 1)
	require.Equal(t, 8081, inA[0].ServicePort)

	_, all, err := s.ServiceNodes(nil, "web", acl.WildcardEnterpriseMeta(), "")
	require.NoError(t, err)
	require.Len(t, all, 2)

	_, nodeSvcs, err := s.NodeServices(nil, "n1", teamA, "")
	require.NoError(t, err)
	require.Len(t, nodeSvcs.Services, 1)
	require.Equal(t, 8081, nodeSvcs.Services["web1"].Port)

	_, list, err := s.ServiceList(nil, teamA, "")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "team-a", list[0].NamespaceOrEmpty())
}

func TestStore_NamespaceCatalogChecks(t *testing.T) {
	s := testNamespacedCatalog(t)
	teamA := &acl.EnterpriseMeta{Namespace: "team-a"}

	_, csn, err := s.CheckServiceNodes(nil, "web", teamA, "")
	require.NoError(t, err)
	require.Len(t, csn, 1)
	ids := make([]string, 0, len(csn[0].Checks))
	for _, c := range csn[0].Checks {
		ids = append(ids, string(c.CheckID)+"/"+c.NamespaceOrDefault())
	}
	require.ElementsMatch(t, []string{"serf/default", "web-check/team-a"}, ids,
		"a service in a namespace gets the node checks of the default namespace")

	_, checks, err := s.NodeChecks(nil, "n1", teamA, "")
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "web-check", string(checks[0].CheckID))
}

func TestStore_NamespaceCatalogDeleteNode(t *testing.T) {
	s := testNamespacedCatalog(t)

	require.NoError(t, s.DeleteNode(10, "n1", nil, ""))

	_, all, err := s.ServiceNodes(nil, "web", acl.WildcardEnterpriseMeta(), "")
	require.NoError(t, err)
	require.Empty(t, all, "a node delete removes the services of each namespace")
	_, checks, err := s.NodeChecks(nil, "n1", structs.WildcardEnterpriseMetaInDefaultPartition(), "")
	require.NoError(t, err)
	require.Empty(t, checks)
}

func TestStore_NamespaceVirtualIPsAndKindNames(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.SystemMetadataSet(1, &structs.SystemMetadataEntry{
		Key: structs.SystemMetadataVirtualIPsEnabled, Value: "true",
	}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, s.EnsureNode(3, &structs.Node{Node: "n1", Address: "127.0.0.1"}))

	vips := make(map[string]string)
	for i, ns := range []string{"", "team-a"} {
		meta := acl.EnterpriseMeta{Namespace: ns}
		require.NoError(t, s.EnsureService(uint64(4+i), "n1", &structs.NodeService{
			ID: "web1", Service: "web", Port: 8080,
			Connect:        structs.ServiceConnect{Native: true},
			EnterpriseMeta: meta,
		}))
		vip, err := s.VirtualIPForService(structs.PeeredServiceName{
			ServiceName: structs.NewServiceName("web", &meta),
		})
		require.NoError(t, err)
		require.NotEmpty(t, vip)
		vips[ns] = vip
	}
	require.NotEqual(t, vips[""], vips["team-a"], "each namespace gets its own virtual IP")

	_, names, err := s.ServiceNamesOfKind(nil, structs.ServiceKindConnectEnabled)
	require.NoError(t, err)
	require.Len(t, names, 2, "each namespace has its own row")
}

func TestStore_NamespaceSessions(t *testing.T) {
	s := testNamespacedCatalog(t)
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}

	err := s.SessionCreate(20, &structs.Session{
		ID: "11111111-2222-3333-4444-555555555555", Node: "n1",
		EnterpriseMeta: acl.EnterpriseMeta{Namespace: "missing"},
	})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)

	sess := &structs.Session{
		ID:             "aaaaaaaa-2222-3333-4444-555555555555",
		Node:           "n1",
		NodeChecks:     []string{"serf"},
		ServiceChecks:  []structs.ServiceCheck{{ID: "web-check"}},
		EnterpriseMeta: teamA,
	}
	require.NoError(t, s.SessionCreate(21, sess))

	_, got, err := s.SessionGet(nil, sess.ID, nil)
	require.NoError(t, err)
	require.Nil(t, got, "a read in another namespace does not find the session")
	_, got, err = s.SessionGet(nil, sess.ID, &teamA)
	require.NoError(t, err)
	require.NotNil(t, got)

	_, list, err := s.SessionList(nil, nil)
	require.NoError(t, err)
	require.Empty(t, list)
	_, list, err = s.SessionListAll(nil)
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, list, err = s.NodeSessions(nil, "n1", &teamA)
	require.NoError(t, err)
	require.Len(t, list, 1)

	require.NoError(t, s.SessionDestroy(22, sess.ID, nil), "a destroy in another namespace does nothing")
	_, got, err = s.SessionGet(nil, sess.ID, acl.WildcardEnterpriseMeta())
	require.NoError(t, err)
	require.NotNil(t, got)

	// The service check of the default namespace has the same ID. It does not
	// end the session.
	require.NoError(t, s.EnsureCheck(23, &structs.HealthCheck{
		Node: "n1", CheckID: "web-check", ServiceID: "web1", ServiceName: "web", Status: "critical",
	}))
	_, got, err = s.SessionGet(nil, sess.ID, &teamA)
	require.NoError(t, err)
	require.NotNil(t, got)

	require.NoError(t, s.EnsureCheck(24, &structs.HealthCheck{
		Node: "n1", CheckID: "web-check", ServiceID: "web1", ServiceName: "web", Status: "critical",
		EnterpriseMeta: teamA,
	}))
	_, got, err = s.SessionGet(nil, sess.ID, &teamA)
	require.NoError(t, err)
	require.Nil(t, got, "a critical check of the session ends the session")
}

func TestStore_NamespaceSessionsDeleteNode(t *testing.T) {
	s := testNamespacedCatalog(t)
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}
	sess := &structs.Session{ID: "bbbbbbbb-2222-3333-4444-555555555555", Node: "n1", EnterpriseMeta: teamA}
	require.NoError(t, s.SessionCreate(20, sess))

	require.NoError(t, s.DeleteNode(21, "n1", nil, ""))
	_, got, err := s.SessionGet(nil, sess.ID, acl.WildcardEnterpriseMeta())
	require.NoError(t, err)
	require.Nil(t, got, "a node delete removes the sessions of each namespace")
}

func TestStore_NamespaceKVs(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}

	require.NoError(t, s.KVSSet(2, &structs.DirEntry{Key: "app/one", Value: []byte("d")}))
	require.NoError(t, s.KVSSet(3, &structs.DirEntry{Key: "app/one", Value: []byte("a"), EnterpriseMeta: teamA}))
	require.NoError(t, s.KVSSet(4, &structs.DirEntry{Key: "app/two", Value: []byte("a2"), EnterpriseMeta: teamA}))

	_, e, err := s.KVSGet(nil, "app/one", nil)
	require.NoError(t, err)
	require.Equal(t, "d", string(e.Value))
	_, e, err = s.KVSGet(nil, "app/one", &teamA)
	require.NoError(t, err)
	require.Equal(t, "a", string(e.Value))

	_, list, err := s.KVSList(nil, "app/", &teamA)
	require.NoError(t, err)
	require.Len(t, list, 2)
	_, list, err = s.KVSList(nil, "", nil)
	require.NoError(t, err)
	require.Len(t, list, 1)

	_, _, err = s.KVSList(nil, "app/", acl.WildcardEnterpriseMeta())
	require.ErrorContains(t, err, "wildcard")

	require.NoError(t, s.KVSDeleteTree(5, "app/", &teamA))
	_, list, err = s.KVSList(nil, "app/", &teamA)
	require.NoError(t, err)
	require.Empty(t, list)
	_, e, err = s.KVSGet(nil, "app/one", nil)
	require.NoError(t, err)
	require.NotNil(t, e, "a tree delete in team-a does not remove the keys of default")

	idx, _, err := s.KVSList(nil, "app/", &teamA)
	require.NoError(t, err)
	require.Equal(t, uint64(5), idx, "the tombstone of the namespace gives the index")
}

func TestStore_NamespaceKVWriteChecks(t *testing.T) {
	s := testStateStore(t)
	missing := acl.EnterpriseMeta{Namespace: "missing"}

	err := s.KVSSet(1, &structs.DirEntry{Key: "k", EnterpriseMeta: missing})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)

	_, err = s.KVSSetCAS(1, &structs.DirEntry{Key: "k", EnterpriseMeta: missing})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)

	_, err = s.KVSLock(1, &structs.DirEntry{Key: "k", Session: "x", EnterpriseMeta: missing})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)

	results, errs := s.TxnRW(1, structs.TxnOps{{KV: &structs.TxnKVOp{
		Verb:   "set",
		DirEnt: structs.DirEntry{Key: "k", EnterpriseMeta: missing},
	}}})
	require.Nil(t, results)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Error(), "namespace not found")
}

func TestDelay_Namespaces(t *testing.T) {
	d := NewDelay()
	teamA := &acl.EnterpriseMeta{Namespace: "team-a"}
	now := time.Now()
	d.SetExpiration("lock", now, time.Minute, teamA)

	require.True(t, d.GetExpiration("lock", nil).IsZero(), "the delay of team-a does not apply to default")
	require.Equal(t, now.Add(time.Minute), d.GetExpiration("lock", teamA))
	require.Equal(t, now.Add(time.Minute), d.GetExpiration("lock", &acl.EnterpriseMeta{Namespace: "TEAM-A"}))
}

func TestStore_NamespaceConfigEntries(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}

	require.NoError(t, s.EnsureConfigEntry(2, &structs.ServiceConfigEntry{
		Kind: structs.ServiceDefaults, Name: "web", Protocol: "http",
	}))
	require.NoError(t, s.EnsureConfigEntry(3, &structs.ServiceConfigEntry{
		Kind: structs.ServiceDefaults, Name: "web", Protocol: "grpc", EnterpriseMeta: teamA,
	}))

	_, e, err := s.ConfigEntry(nil, structs.ServiceDefaults, "web", nil)
	require.NoError(t, err)
	require.Equal(t, "http", asType[*structs.ServiceConfigEntry](e).Protocol)
	_, e, err = s.ConfigEntry(nil, structs.ServiceDefaults, "web", &teamA)
	require.NoError(t, err)
	require.Equal(t, "grpc", asType[*structs.ServiceConfigEntry](e).Protocol)

	_, list, err := s.ConfigEntriesByKind(nil, structs.ServiceDefaults, &teamA)
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, list, err = s.ConfigEntriesByKind(nil, "", nil)
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, list, err = s.ConfigEntriesByKind(nil, structs.ServiceDefaults, acl.WildcardEnterpriseMeta())
	require.NoError(t, err)
	require.Len(t, list, 2)

	require.NoError(t, s.DeleteConfigEntry(4, structs.ServiceDefaults, "web", &teamA))
	_, e, err = s.ConfigEntry(nil, structs.ServiceDefaults, "web", nil)
	require.NoError(t, err)
	require.NotNil(t, e, "a delete in team-a does not remove the entry of default")

	err = s.EnsureConfigEntry(5, &structs.ServiceConfigEntry{
		Kind: structs.ServiceDefaults, Name: "web", EnterpriseMeta: acl.EnterpriseMeta{Namespace: "missing"},
	})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)
}

func TestStore_NamespaceIntentions(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}

	require.NoError(t, s.EnsureConfigEntry(2, &structs.ServiceIntentionsConfigEntry{
		Kind: structs.ServiceIntentions, Name: "db",
		Sources: []*structs.SourceIntention{{Name: "web", Action: structs.IntentionActionAllow}},
	}))
	require.NoError(t, s.EnsureConfigEntry(3, &structs.ServiceIntentionsConfigEntry{
		Kind: structs.ServiceIntentions, Name: "db", EnterpriseMeta: teamA,
		Sources: []*structs.SourceIntention{{Name: "web", Action: structs.IntentionActionDeny, EnterpriseMeta: teamA}},
	}))

	_, list, err := s.Intentions(nil, nil)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, structs.IntentionActionAllow, list[0].Action)

	_, list, err = s.Intentions(nil, &teamA)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, structs.IntentionActionDeny, list[0].Action)

	_, list, err = s.Intentions(nil, acl.WildcardEnterpriseMeta())
	require.NoError(t, err)
	require.Len(t, list, 2)

	tx := s.db.Txn(false)
	defer tx.Abort()
	iter, err := tx.Get(tableConfigEntries, indexSource, structs.NewServiceName("web", &teamA))
	require.NoError(t, err)
	var n int
	for v := iter.Next(); v != nil; v = iter.Next() {
		n++
		require.Equal(t, "team-a", asType[structs.ConfigEntry](v).GetEnterpriseMeta().NamespaceOrDefault())
	}
	require.Equal(t, 1, n, "the source index keeps the namespace of the source")
}

func TestStore_NamespaceACLPolicies(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "team-b"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}
	teamB := acl.EnterpriseMeta{Namespace: "team-b"}

	defaultID, teamAID, teamBID := testUUID(), testUUID(), testUUID()
	require.NoError(t, s.ACLPolicySet(3, &structs.ACLPolicy{ID: defaultID, Name: "ops", Rules: `node_prefix "" { policy = "read" }`}))
	require.NoError(t, s.ACLPolicySet(4, &structs.ACLPolicy{ID: teamAID, Name: "ops", Rules: `key_prefix "" { policy = "read" }`, EnterpriseMeta: teamA}))
	require.NoError(t, s.ACLPolicySet(5, &structs.ACLPolicy{ID: teamBID, Name: "ops", Rules: `key_prefix "" { policy = "read" }`, EnterpriseMeta: teamB}))

	_, p, err := s.ACLPolicyGetByName(nil, "ops", &teamA)
	require.NoError(t, err)
	require.Equal(t, teamAID, p.ID)
	_, p, err = s.ACLPolicyGetByName(nil, "ops", nil)
	require.NoError(t, err)
	require.Equal(t, defaultID, p.ID)

	_, p, err = s.ACLPolicyGetByID(nil, teamAID, &teamB)
	require.NoError(t, err)
	require.Nil(t, p, "a read by ID in team-b does not find a policy of team-a")
	_, p, err = s.ACLPolicyGetByID(nil, teamAID, nil)
	require.NoError(t, err)
	require.NotNil(t, p, "a read by ID without a namespace finds the policy")

	_, list, err := s.ACLPolicyList(nil, &teamA)
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, list, err = s.ACLPolicyList(nil, acl.WildcardEnterpriseMeta())
	require.NoError(t, err)
	require.Len(t, list, 3)

	// A token in team-a can link a policy of team-a or of default.
	token := &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), EnterpriseMeta: teamA,
		Policies: []structs.ACLTokenPolicyLink{{ID: defaultID}, {ID: teamAID}},
	}
	require.NoError(t, s.ACLTokenSet(6, token))

	// A token in team-a cannot link a policy of team-b.
	err = s.ACLTokenSet(7, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), EnterpriseMeta: teamA,
		Policies: []structs.ACLTokenPolicyLink{{ID: teamBID}},
	})
	require.ErrorContains(t, err, "no such policy")

	// A token in default cannot link a policy of team-a.
	err = s.ACLTokenSet(8, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(),
		Policies: []structs.ACLTokenPolicyLink{{ID: teamAID}},
	})
	require.ErrorContains(t, err, "no such policy")

	_, got, err := s.ACLTokenGetBySecret(nil, token.SecretID, nil)
	require.NoError(t, err)
	require.NotNil(t, got, "a secret finds the token in each namespace")
	_, got, err = s.ACLTokenGetByAccessor(nil, token.AccessorID, structs.DefaultEnterpriseMetaInDefaultPartition())
	require.NoError(t, err)
	require.Nil(t, got, "a read by accessor in default does not find a token of team-a")
	_, got, err = s.ACLTokenGetByAccessor(nil, token.AccessorID, &teamA)
	require.NoError(t, err)
	require.NotNil(t, got)

	_, tokens, err := s.ACLTokenList(nil, true, true, "", "", "", nil, &teamA)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	_, tokens, err = s.ACLTokenList(nil, true, true, "", "", "", nil, nil)
	require.NoError(t, err)
	require.Empty(t, tokens)

	err = s.ACLPolicySet(9, &structs.ACLPolicy{ID: testUUID(), Name: "x", EnterpriseMeta: acl.EnterpriseMeta{Namespace: "missing"}})
	require.ErrorIs(t, err, acl.ErrNamespaceNotFound)
}

func TestStore_NamespaceACLAuthMethods(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}

	require.NoError(t, s.ACLAuthMethodSet(2, &structs.ACLAuthMethod{Name: "k8s", Type: "testing", Description: "default"}))
	require.NoError(t, s.ACLAuthMethodSet(3, &structs.ACLAuthMethod{Name: "k8s", Type: "testing", Description: "team-a", EnterpriseMeta: teamA}))

	_, m, err := s.ACLAuthMethodGetByName(nil, "k8s", &teamA)
	require.NoError(t, err)
	require.Equal(t, "team-a", m.Description)
	_, m, err = s.ACLAuthMethodGetByName(nil, "k8s", nil)
	require.NoError(t, err)
	require.Equal(t, "default", m.Description)

	_, methods, err := s.ACLAuthMethodList(nil, &teamA)
	require.NoError(t, err)
	require.Len(t, methods, 1)

	require.NoError(t, s.ACLBindingRuleSet(4, &structs.ACLBindingRule{
		ID: testUUID(), AuthMethod: "k8s", BindType: structs.BindingRuleBindTypeService, BindName: "a", EnterpriseMeta: teamA,
	}))
	require.NoError(t, s.ACLBindingRuleSet(5, &structs.ACLBindingRule{
		ID: testUUID(), AuthMethod: "k8s", BindType: structs.BindingRuleBindTypeService, BindName: "d",
	}))
	_, rules, err := s.ACLBindingRuleList(nil, "k8s", &teamA)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, "a", rules[0].BindName)
	_, rules, err = s.ACLBindingRuleList(nil, "", nil)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, "d", rules[0].BindName)

	// The auth method in default puts a token in team-a. The token keeps the
	// namespace of the auth method.
	token := &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), AuthMethod: "k8s", Local: true, EnterpriseMeta: teamA,
		ServiceIdentities: []*structs.ACLServiceIdentity{{ServiceName: "web"}},
	}
	require.NoError(t, s.ACLTokenSet(6, token))

	_, tokens, err := s.ACLTokenList(nil, true, true, "", "", "k8s", nil, &teamA)
	require.NoError(t, err)
	require.Len(t, tokens, 1, "the token of the auth method of default")
	_, tokens, err = s.ACLTokenList(nil, true, true, "", "", "k8s", &teamA, &teamA)
	require.NoError(t, err)
	require.Empty(t, tokens, "the auth method of team-a made no token")

	_, tokens, err = s.ACLTokenListWithParameters(nil, &ACLTokenListParameters{Local: true, Global: true, ServiceName: "web", EnterpriseMeta: &teamA})
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	_, tokens, err = s.ACLTokenListWithParameters(nil, &ACLTokenListParameters{Local: true, Global: true, ServiceName: "web"})
	require.NoError(t, err)
	require.Empty(t, tokens)
}

func TestStore_NamespaceACLNodeIdentities(t *testing.T) {
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}
	nodeIDs := []*structs.ACLNodeIdentity{{NodeName: "n1", Datacenter: "dc1"}}

	err := s.ACLTokenSet(2, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), NodeIdentities: nodeIDs, EnterpriseMeta: teamA,
	})
	require.ErrorContains(t, err, "node identities are only allowed in the namespace default")

	err = s.ACLRoleSet(3, &structs.ACLRole{ID: testUUID(), Name: "r", NodeIdentities: nodeIDs, EnterpriseMeta: teamA})
	require.ErrorContains(t, err, "node identities are only allowed in the namespace default")

	require.NoError(t, s.ACLTokenSet(4, &structs.ACLToken{
		AccessorID: testUUID(), SecretID: testUUID(), NodeIdentities: nodeIDs,
	}))
}

// TestStore_IntentionMatch_Namespace checks that an intention match reads
// the intentions of the namespace of the entry (ADR-0024).
func TestStore_IntentionMatch_Namespace(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	require.NoError(t, s.EnsureConfigEntry(2, &structs.ServiceIntentionsConfigEntry{
		Kind: structs.ServiceIntentions, Name: "api", EnterpriseMeta: teamA,
		Sources: []*structs.SourceIntention{{Name: "web", Namespace: "team-a", Action: structs.IntentionActionAllow}},
	}))

	match := func(ns string) []structs.Intentions {
		_, out, err := s.IntentionMatch(nil, &structs.IntentionQueryMatch{
			Type:    structs.IntentionMatchDestination,
			Entries: []structs.IntentionMatchEntry{{Namespace: ns, Name: "api"}},
		})
		require.NoError(t, err)
		return out
	}
	inTeamA := match("team-a")
	require.Len(t, inTeamA, 1)
	require.Len(t, inTeamA[0], 1)
	require.Equal(t, "team-a", inTeamA[0][0].SourceNS)
	inDefault := match("default")
	require.Len(t, inDefault, 1)
	require.Empty(t, inDefault[0], "the default namespace has no intention for api")
}

// TestStore_ProxyDefaults_Namespace checks that a service in a namespace
// uses the proxy-defaults entry of the default namespace (ADR-0024).
func TestStore_ProxyDefaults_Namespace(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, s.EnsureConfigEntry(2, &structs.ProxyConfigEntry{
		Kind: structs.ProxyDefaults, Name: structs.ProxyConfigGlobal,
		Config: map[string]interface{}{"protocol": "http"},
	}))
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	_, res, err := s.ReadResolvedServiceConfigEntries(nil, "web", &teamA, nil, structs.ProxyModeDefault)
	require.NoError(t, err)
	proxy := res.ProxyDefaults[teamA.PartitionOrDefault()]
	require.NotNil(t, proxy, "the service in team-a gets the global proxy-defaults")
	require.Equal(t, "http", proxy.Config["protocol"])
}

// TestStore_GatewayWildcard_OtherNamespace checks the wildcard row of a
// terminating gateway. The row links the services of its own namespace. It
// does not link the services of the namespace of the gateway (ADR-0024).
func TestStore_GatewayWildcard_OtherNamespace(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	testRegisterNode(t, s, 2, "node1")
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	require.NoError(t, s.EnsureService(3, "node1", &structs.NodeService{ID: "db", Service: "db", Port: 5432, EnterpriseMeta: teamA}))
	require.NoError(t, s.EnsureService(4, "node1", &structs.NodeService{ID: "cache", Service: "cache", Port: 6379}))
	require.NoError(t, s.EnsureConfigEntry(5, &structs.TerminatingGatewayConfigEntry{
		Kind: structs.TerminatingGateway, Name: "gateway",
		Services: []structs.LinkedService{{Name: "*", EnterpriseMeta: teamA}},
	}))

	_, linked, err := s.GatewayServices(nil, "gateway", nil)
	require.NoError(t, err)
	names := make([]string, 0, len(linked))
	for _, gs := range linked {
		if gs.Service.Name != structs.WildcardSpecifier {
			names = append(names, gs.Service.String())
		}
	}
	require.Equal(t, []string{"team-a/db"}, names)
}

// TestStore_IntentionMatchSource_WildcardNamespace checks that a match by
// source finds an intention whose source is "*/*", each service in each
// namespace (ADR-0024).
func TestStore_IntentionMatchSource_WildcardNamespace(t *testing.T) {
	t.Parallel()
	s := testStateStore(t)
	require.NoError(t, s.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "team-b"}))
	teamB := structs.NewEnterpriseMetaInDefaultPartition("team-b")
	entry := &structs.ServiceIntentionsConfigEntry{
		Kind: structs.ServiceIntentions, Name: "api", EnterpriseMeta: teamB,
		Sources: []*structs.SourceIntention{
			{Name: "*", Namespace: "*", Action: structs.IntentionActionDeny},
			{Name: "web", Namespace: "team-a", Action: structs.IntentionActionAllow},
		},
	}
	// The endpoint normalizes the entry, and so computes the precedence.
	require.NoError(t, entry.Normalize())
	require.NoError(t, s.EnsureConfigEntry(3, entry))

	_, out, err := s.IntentionMatch(nil, &structs.IntentionQueryMatch{
		Type:    structs.IntentionMatchSource,
		Entries: []structs.IntentionMatchEntry{{Namespace: "team-a", Name: "web"}},
	})
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0], 2, "the exact source and the */* source match")
	require.Equal(t, "team-a", out[0][0].SourceNS, "the exact source has the higher precedence")
	require.Equal(t, 9, out[0][0].Precedence)
	require.Equal(t, "*", out[0][1].SourceNS)
	require.Equal(t, 7, out[0][1].Precedence)

	_, dest, err := s.IntentionMatch(nil, &structs.IntentionQueryMatch{
		Type:    structs.IntentionMatchDestination,
		Entries: []structs.IntentionMatchEntry{{Namespace: "team-b", Name: "api"}},
	})
	require.NoError(t, err)
	require.Len(t, dest[0], 2)
}
