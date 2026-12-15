// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"

	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/testrpc"
)

func testNamespaceApply(codec rpc.ClientCodec, token string, op structs.NamespaceOp, ns *structs.Namespace) (*structs.Namespace, error) {
	args := structs.NamespaceApplyRequest{
		Datacenter:   "dc1",
		Op:           op,
		Namespace:    *ns,
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var out structs.Namespace
	err := msgpackrpc.CallWithCodec(codec, "Namespace.Apply", &args, &out)
	return &out, err
}

func testNamespaceRead(t *testing.T, codec rpc.ClientCodec, token, name string) *structs.Namespace {
	t.Helper()
	args := structs.NamespaceSpecificRequest{Datacenter: "dc1", Name: name, QueryOptions: structs.QueryOptions{Token: token}}
	var out structs.NamespaceResponse
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Namespace.Read", &args, &out))
	return out.Namespace
}

func testNamespaceList(t *testing.T, codec rpc.ClientCodec, token string) *structs.NamespaceListResponse {
	t.Helper()
	args := structs.DCSpecificRequest{Datacenter: "dc1", QueryOptions: structs.QueryOptions{Token: token}}
	var out structs.NamespaceListResponse
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Namespace.List", &args, &out))
	return &out
}

func TestNamespaceEndpoint_ApplyReadList(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() {
		if err := codec.Close(); err != nil {
			t.Logf("failed to close the RPC client: %v", err)
		}
	})
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	policy, err := upsertTestPolicyWithRules(codec, root, "dc1", `key_prefix: "": policy: "read"`)
	require.NoError(t, err)

	out, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{
		Name:        "Team-A",
		Description: "team a",
		ACLs:        &structs.NamespaceACLConfig{PolicyDefaults: []structs.ACLLink{{Name: policy.Name}}},
	})
	require.NoError(t, err)
	require.Equal(t, "team-a", out.Name, "the server makes the name lowercase")
	require.Equal(t, policy.ID, out.ACLs.PolicyDefaults[0].ID, "the server keeps the ID of each link")

	got := testNamespaceRead(t, codec, root, "team-a")
	require.NotNil(t, got)
	require.Equal(t, "team a", got.Description)
	require.Nil(t, testNamespaceRead(t, codec, root, "missing"))

	list := testNamespaceList(t, codec, root)
	require.Len(t, list.Namespaces, 2)
	require.False(t, list.ResultsFilteredByACLs)

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "bad_name"})
	require.ErrorContains(t, err, "invalid namespace name")

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{
		Name: "team-b",
		ACLs: &structs.NamespaceACLConfig{PolicyDefaults: []structs.ACLLink{{Name: "missing-policy"}}},
	})
	require.ErrorContains(t, err, "no target for the link")

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpDelete, &structs.Namespace{Name: "default"})
	require.ErrorContains(t, err, "cannot delete the namespace")

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpDelete, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	got = testNamespaceRead(t, codec, root, "team-a")
	require.NotNil(t, got, "a namespace with a delete request stays until the leader deletes it")
	require.NotNil(t, got.DeletedAt)

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.ErrorContains(t, err, acl.ErrNamespaceBeingDeleted.Error())
}

func TestNamespaceEndpoint_ACL(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() {
		if err := codec.Close(); err != nil {
			t.Logf("failed to close the RPC client: %v", err)
		}
	})
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	for _, name := range []string{"team-a", "team-b"} {
		_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: name})
		require.NoError(t, err)
	}

	token, err := upsertTestTokenWithPolicyRules(codec, root, "dc1", `namespace: "team-a": policy: "write"`)
	require.NoError(t, err)

	_, err = testNamespaceApply(codec, token.SecretID, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a", Description: "mine"})
	require.NoError(t, err)
	_, err = testNamespaceApply(codec, token.SecretID, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-b"})
	require.True(t, acl.IsErrPermissionDenied(err), "no write access to team-b: %v", err)

	list := testNamespaceList(t, codec, token.SecretID)
	names := make([]string, 0, len(list.Namespaces))
	for _, ns := range list.Namespaces {
		names = append(names, ns.Name)
	}
	require.ElementsMatch(t, []string{"default", "team-a"}, names)
	require.True(t, list.ResultsFilteredByACLs)

	args := structs.NamespaceSpecificRequest{Datacenter: "dc1", Name: "team-b", QueryOptions: structs.QueryOptions{Token: token.SecretID}}
	var out structs.NamespaceResponse
	err = msgpackrpc.CallWithCodec(codec, "Namespace.Read", &args, &out)
	require.True(t, acl.IsErrPermissionDenied(err), "no read access to team-b: %v", err)
}

func TestNamespaceEndpoint_RequestNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() {
		if err := codec.Close(); err != nil {
			t.Logf("failed to close the RPC client: %v", err)
		}
	})
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)

	put := func(ns string) error {
		return testKVSet(codec, root, ns, "app/config")
	}
	get := func(ns string) structs.DirEntries {
		args := structs.KeyRequest{
			Datacenter:     "dc1",
			Key:            "app/config",
			EnterpriseMeta: structs.NewEnterpriseMetaInDefaultPartition(ns),
			QueryOptions:   structs.QueryOptions{Token: root},
		}
		var out structs.IndexedDirEntries
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "KVS.Get", &args, &out))
		return out.Entries
	}

	require.NoError(t, put("team-a"))
	entries := get("team-a")
	require.Len(t, entries, 1)
	require.Equal(t, "team-a", string(entries[0].Value))
	require.Empty(t, get(""), "the key of team-a is not in default")

	require.ErrorContains(t, put("missing"), "namespace not found")
	require.ErrorContains(t, put("Bad_Name"), "invalid namespace name")

	limited, err := upsertTestTokenWithPolicyRules(codec, root, "dc1", `key_prefix: "": policy: "write"`)
	require.NoError(t, err)
	err = testKVSet(codec, limited.SecretID, "team-a", "app/other")
	require.True(t, acl.IsErrPermissionDenied(err), "top-level rules apply only in the namespace of the token: %v", err)
}

// testKVSet writes the key into the namespace ns. The value is the name of
// the namespace.
func testKVSet(codec rpc.ClientCodec, token, ns, key string) error {
	args := structs.KVSRequest{
		Datacenter: "dc1",
		Op:         api.KVSet,
		DirEnt: structs.DirEntry{
			Key:            key,
			Value:          []byte(ns),
			EnterpriseMeta: structs.NewEnterpriseMetaInDefaultPartition(ns),
		},
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var ok bool
	return msgpackrpc.CallWithCodec(codec, "KVS.Apply", &args, &ok)
}

// TestNamespaceEndpoint_OtherPartition checks that the endpoint refuses a
// namespace in a partition other than default until step 4 of ADR-0025.
func TestNamespaceEndpoint_OtherPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a", Partition: "p1"})
	require.ErrorContains(t, err, acl.ErrPartitionNotFound.Error())

	out, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a", Partition: "Default"})
	require.NoError(t, err)
	require.Empty(t, out.Partition, "the default partition has the normal form")
}
