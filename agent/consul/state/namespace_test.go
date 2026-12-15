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
		idx, ns, err := s.NamespaceGet(nil, name)
		require.NoError(t, err)
		require.Equal(t, uint64(0), idx)
		require.Equal(t, structs.DefaultNamespace(), ns, name)
	}

	_, list, err := s.NamespaceList(nil)
	require.NoError(t, err)
	require.Equal(t, []*structs.Namespace{structs.DefaultNamespace()}, list)

	_, ns, err := s.NamespaceGet(nil, "team-a")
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

	idx, got, err := s.NamespaceGet(nil, "TEAM-B")
	require.NoError(t, err)
	require.Equal(t, uint64(7), idx)
	require.Equal(t, "team-b", got.Name)
	require.Equal(t, "new", got.Description)
	require.Nil(t, got.Meta, "an update replaces the definition")
	require.Equal(t, structs.RaftIndex{CreateIndex: 5, ModifyIndex: 7}, got.RaftIndex)

	_, list, err := s.NamespaceList(nil)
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

	_, got, err := s.NamespaceGet(nil, "gone")
	require.NoError(t, err)
	require.True(t, got.IsDeleted(), "a read of a namespace with a delete request still works")
}

func TestStore_NamespaceDelete(t *testing.T) {
	s := testStateStore(t)

	require.ErrorContains(t, s.NamespaceDelete(1, "default"), "cannot delete")
	require.ErrorContains(t, s.NamespaceDelete(1, ""), "cannot delete")
	require.NoError(t, s.NamespaceDelete(1, "missing"))

	require.NoError(t, s.NamespaceSet(2, &structs.Namespace{Name: "temp"}))
	ws := memdb.NewWatchSet()
	_, _, err := s.NamespaceGet(ws, "temp")
	require.NoError(t, err)

	require.NoError(t, s.NamespaceDelete(3, "TEMP"))
	require.True(t, watchFired(ws))

	idx, got, err := s.NamespaceGet(nil, "temp")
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

	idx, list, err := s2.NamespaceList(nil)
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
	_, checks, err := s.NodeChecks(nil, "n1", acl.WildcardEnterpriseMeta(), "")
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
