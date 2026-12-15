// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
)

// testExportWeb writes the exported-services entry of the partition from. The
// entry exports the service web to the partition consumer.
func testExportWeb(codec rpc.ClientCodec, token, from, consumer string) error {
	args := structs.ConfigEntryRequest{
		Datacenter: "dc1",
		Entry: &structs.ExportedServicesConfigEntry{
			Name:     from,
			Services: []structs.ExportedService{{Name: "web", Consumers: []structs.ServiceConsumer{{Partition: consumer}}}},
		},
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var ok bool
	return msgpackrpc.CallWithCodec(codec, "ConfigEntry.Apply", &args, &ok)
}

// testP1Nodes gives the number of the instances of the service in the
// partition p1 that the token can read.
func testP1Nodes(t *testing.T, codec rpc.ClientCodec, token, service string) int {
	t.Helper()
	args := structs.ServiceSpecificRequest{
		Datacenter: "dc1", ServiceName: service,
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("p1", ""),
		QueryOptions:   structs.QueryOptions{Token: token},
	}
	var out structs.IndexedCheckServiceNodes
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Health.ServiceNodes", &args, &out))
	return len(out.Nodes)
}

// TestExportedServices_PartitionConsumer checks the read access of a token
// to the services that another partition exports (ADR-0025 batch 7c).
func TestExportedServices_PartitionConsumer(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	tokens := make(map[string]string)
	for _, name := range []string{"p1", "p2", "p3"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
		meta := acl.NewEnterpriseMetaWithPartition(name, "")
		token, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `
service_prefix: "": policy: "write"
node_prefix: "": policy: "write"
mesh: "write"`, &meta)
		require.NoError(t, err)
		tokens[name] = token.SecretID
	}
	register := func(token, node, service string) error {
		p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
		args := structs.RegisterRequest{
			Datacenter: "dc1", Node: node, Address: "127.0.0.1", EnterpriseMeta: p1,
			Service:      &structs.NodeService{ID: service, Service: service, EnterpriseMeta: p1},
			WriteRequest: structs.WriteRequest{Token: token},
		}
		var out struct{}
		return msgpackrpc.CallWithCodec(codec, "Catalog.Register", &args, &out)
	}
	require.NoError(t, register(root, "n1", "web"))
	require.NoError(t, register(root, "n1", "db"))

	require.Equal(t, 1, testP1Nodes(t, codec, tokens["p1"], "web"))
	require.Zero(t, testP1Nodes(t, codec, tokens["p2"], "web"), "there is no export")

	err := testExportWeb(codec, tokens["p2"], "p1", "p2")
	require.True(t, acl.IsErrPermissionDenied(err), "a token of the consumer cannot write the exports of p1: %v", err)
	require.ErrorContains(t, testExportWeb(codec, root, "p9", "p2"), "p9", "the partition of the entry must exist")
	require.NoError(t, testExportWeb(codec, tokens["p1"], "p1", "p2"))

	require.Equal(t, 1, testP1Nodes(t, codec, tokens["p2"], "web"))
	require.Zero(t, testP1Nodes(t, codec, tokens["p2"], "db"), "p1 does not export db")
	require.Zero(t, testP1Nodes(t, codec, tokens["p3"], "web"), "p3 is not a consumer")
	err = register(tokens["p2"], "n1", "web")
	require.True(t, acl.IsErrPermissionDenied(err), "an export gives no write access: %v", err)

	require.NoError(t, testExportWeb(codec, tokens["p1"], "p1", "p3"))
	require.Zero(t, testP1Nodes(t, codec, tokens["p2"], "web"), "the change applies to a token in the cache")
	require.Equal(t, 1, testP1Nodes(t, codec, tokens["p3"], "web"))
}
