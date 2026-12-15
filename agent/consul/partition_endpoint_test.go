// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

func testPartitionApply(codec rpc.ClientCodec, token string, op structs.PartitionOp, p *structs.Partition) (*structs.Partition, error) {
	args := structs.PartitionApplyRequest{Datacenter: "dc1", Op: op, Partition: *p, WriteRequest: structs.WriteRequest{Token: token}}
	var out structs.Partition
	err := msgpackrpc.CallWithCodec(codec, "Partition.Apply", &args, &out)
	return &out, err
}

func testPartitionRead(codec rpc.ClientCodec, token, name string) (*structs.Partition, error) {
	args := structs.PartitionReadRequest{Datacenter: "dc1", Name: name, QueryOptions: structs.QueryOptions{Token: token}}
	var out structs.PartitionResponse
	err := msgpackrpc.CallWithCodec(codec, "Partition.Read", &args, &out)
	return out.Partition, err
}

func testPartitionList(t *testing.T, codec rpc.ClientCodec, token string) *structs.PartitionListResponse {
	t.Helper()
	args := structs.DCSpecificRequest{Datacenter: "dc1", QueryOptions: structs.QueryOptions{Token: token}}
	var out structs.PartitionListResponse
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Partition.List", &args, &out))
	return &out
}

// testPartitionServer gives the codec of a server with ACLs. The codec
// closes at the end of the test.
func testPartitionServer(t *testing.T) rpc.ClientCodec {
	t.Helper()
	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() {
		if err := codec.Close(); err != nil {
			t.Logf("failed to close the RPC client: %v", err)
		}
	})
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	return codec
}

func TestPartitionEndpoint_ApplyReadList(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken

	out, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "Team-A", Description: "team a", DisableGossip: true})
	require.NoError(t, err)
	require.Equal(t, "team-a", out.Name, "the server makes the name lowercase")
	require.True(t, out.DisableGossip)
	require.NotZero(t, out.ModifyIndex)

	got, err := testPartitionRead(codec, root, "team-a")
	require.NoError(t, err)
	require.Equal(t, "team a", got.Description)
	got, err = testPartitionRead(codec, root, "missing")
	require.NoError(t, err)
	require.Nil(t, got)

	list := testPartitionList(t, codec, root)
	require.Len(t, list.Partitions, 2, "the list has default and team-a")
	require.False(t, list.ResultsFilteredByACLs)

	ns, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "ns1", Partition: "team-a"})
	require.NoError(t, err, "the namespace endpoint accepts a partition that exists")
	require.Equal(t, "team-a", ns.Partition)
	nsArgs := structs.NamespaceSpecificRequest{Datacenter: "dc1", Name: "ns1", Partition: "team-a", QueryOptions: structs.QueryOptions{Token: root}}
	var nsOut structs.NamespaceResponse
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Namespace.Read", &nsArgs, &nsOut))
	require.NotNil(t, nsOut.Namespace)
	require.Nil(t, testNamespaceRead(t, codec, root, "ns1"), "the default partition has no namespace ns1")

	_, err = testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "bad_name"})
	require.ErrorContains(t, err, acl.ErrInvalidPartitionName.Error())
	_, err = testPartitionApply(codec, root, structs.PartitionOpDelete, &structs.Partition{Name: "default"})
	require.ErrorContains(t, err, "cannot delete the partition")

	// The leader deletes the namespace ns1 and then the partition. The
	// state test TestStore_PartitionDeletedCannotReturn checks the refusal
	// of a write during the delete.
	_, err = testPartitionApply(codec, root, structs.PartitionOpDelete, &structs.Partition{Name: "team-a"})
	require.NoError(t, err)
	retry.Run(t, func(r *retry.R) {
		gone, readErr := testPartitionRead(codec, root, "team-a")
		require.NoError(r, readErr)
		require.Nil(r, gone)
	})
}

func TestPartitionEndpoint_ACL(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	for _, name := range []string{"p1", "p2"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
	}

	reader, err := upsertTestTokenWithPolicyRules(codec, root, "dc1", `operator: "read"`)
	require.NoError(t, err)
	_, err = testPartitionRead(codec, reader.SecretID, "p2")
	require.NoError(t, err)
	_, err = testPartitionApply(codec, reader.SecretID, structs.PartitionOpUpsert, &structs.Partition{Name: "p3"})
	require.True(t, acl.IsErrPermissionDenied(err), "operator:read cannot write a partition: %v", err)

	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	inP1, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `key_prefix: "": policy: "write"`, &p1)
	require.NoError(t, err)
	_, err = testPartitionRead(codec, inP1.SecretID, "p1")
	require.NoError(t, err, "a token can read its own partition")
	_, err = testPartitionRead(codec, inP1.SecretID, "p2")
	require.True(t, acl.IsErrPermissionDenied(err), "no read access to p2: %v", err)
	list := testPartitionList(t, codec, inP1.SecretID)
	require.Len(t, list.Partitions, 1)
	require.Equal(t, "p1", list.Partitions[0].Name)
	require.True(t, list.ResultsFilteredByACLs)
}

// TestPartitionEndpoint_KVIsolation checks that a token in a partition
// writes only the KV entries of its partition (ADR-0025 step 4).
func TestPartitionEndpoint_KVIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err)
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	inP1, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `key_prefix: "": policy: "write"`, &p1)
	require.NoError(t, err)

	kvSet := func(token string, entMeta acl.EnterpriseMeta, value string) error {
		args := structs.KVSRequest{
			Datacenter:   "dc1",
			Op:           api.KVSet,
			DirEnt:       structs.DirEntry{Key: "k", Value: []byte(value), EnterpriseMeta: entMeta},
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var ok bool
		return msgpackrpc.CallWithCodec(codec, "KVS.Apply", &args, &ok)
	}
	require.NoError(t, kvSet(inP1.SecretID, p1, "p1"))
	require.NoError(t, kvSet(inP1.SecretID, acl.EnterpriseMeta{}, "p1"), "the token gives its own partition to a request without one")
	// A request keeps the raw name "default" until the merge with the meta
	// of the token. The normal form "" means that the request has no
	// partition, so the token gives its own partition.
	err = kvSet(inP1.SecretID, acl.EnterpriseMeta{Partition: "default"}, "p1")
	require.True(t, acl.IsErrPermissionDenied(err), "a token in p1 cannot write in default: %v", err)
	require.NoError(t, kvSet(root, acl.EnterpriseMeta{}, "default"))
	err = kvSet(root, acl.NewEnterpriseMetaWithPartition("p9", ""), "x")
	require.ErrorContains(t, err, acl.ErrPartitionNotFound.Error())

	kvGet := func(entMeta acl.EnterpriseMeta) string {
		args := structs.KeyRequest{Datacenter: "dc1", Key: "k", EnterpriseMeta: entMeta, QueryOptions: structs.QueryOptions{Token: root}}
		var out structs.IndexedDirEntries
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "KVS.Get", &args, &out))
		require.Len(t, out.Entries, 1)
		return string(out.Entries[0].Value)
	}
	require.Equal(t, "p1", kvGet(p1))
	require.Equal(t, "default", kvGet(acl.EnterpriseMeta{}))
}
