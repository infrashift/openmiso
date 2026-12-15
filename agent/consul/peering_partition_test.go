// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	gogrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/state"
	external "github.com/infrashift/openmiso/agent/grpc-external"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
	"github.com/infrashift/openmiso/sdk/freeport"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// testPeeringServer gives a server of dc that can accept a peering, and a
// client of its peering service.
func testPeeringServer(t *testing.T, dc string) (*Server, pbpeering.PeeringServiceClient) {
	t.Helper()
	ca := connect.TestCA(t, nil)
	root := TestDefaultInitialManagementToken
	_, srv := testServerWithConfig(t, func(c *Config) {
		c.NodeName = "server-" + dc
		c.Datacenter = dc
		c.PrimaryDatacenter = dc
		c.TLSConfig.Domain = "miso"
		c.GRPCTLSPort = freeport.GetOne(t)
		c.ACLsEnabled = true
		c.ACLInitialManagementToken = root
		c.ACLResolverSettings.ACLDefaultPolicy = "deny"
		c.CAConfig = &structs.CAConfiguration{
			ClusterID: connect.TestClusterID,
			Provider:  structs.ConsulCAProvider,
			Config:    map[string]interface{}{"PrivateKey": ca.SigningKey, "RootCert": ca.RootCert},
		}
	})
	testrpc.WaitForLeader(t, srv.RPC, dc)
	addr := srv.config.RPCAddr.String()
	conn, err := gogrpc.NewClient("passthrough:///"+addr,
		gogrpc.WithContextDialer(newServerDialer(addr)),
		gogrpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := conn.Close(); closeErr != nil {
			t.Logf("failed to close the client: %v", closeErr)
		}
	})
	return srv, pbpeering.NewPeeringServiceClient(conn)
}

// withToken gives a context that sends the ACL token.
func withToken(t *testing.T, token string) context.Context {
	t.Helper()
	ctx, err := external.ContextWithQueryOptions(t.Context(), structs.QueryOptions{Token: token})
	require.NoError(t, err)
	return ctx
}

// TestPeering_Partition checks that the peerings of two partitions are
// separate, for the operator and for the tokens of the partitions (ADR-0025
// batch 7e).
func TestPeering_Partition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	srv, client := testPeeringServer(t, "dc1")
	codec := rpcClient(t, srv)
	root := TestDefaultInitialManagementToken
	tokens := make(map[string]string)
	for _, name := range []string{"p1", "p2"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
		meta := acl.NewEnterpriseMetaWithPartition(name, "")
		token, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `peering: "write"`, &meta)
		require.NoError(t, err)
		tokens[name] = token.SecretID
	}
	generate := func(token, partition string) (*structs.PeeringToken, error) {
		resp, err := client.GenerateToken(withToken(t, token), &pbpeering.GenerateTokenRequest{PeerName: "east", Partition: partition})
		if err != nil {
			return nil, err
		}
		raw, err := base64.StdEncoding.DecodeString(resp.PeeringToken)
		require.NoError(t, err)
		var tok structs.PeeringToken
		require.NoError(t, json.Unmarshal(raw, &tok))
		return &tok, nil
	}

	inDefault, err := generate(root, "")
	require.NoError(t, err)
	require.Empty(t, inDefault.Remote.Partition)
	inP1, err := generate(tokens["p1"], "")
	require.NoError(t, err)
	require.Equal(t, "p1", inP1.Remote.Partition, "the token gives its partition to the request")
	inP2, err := generate(root, "P2")
	require.NoError(t, err)
	require.Equal(t, "p2", inP2.Remote.Partition)
	require.NotEqual(t, inP1.PeerID, inP2.PeerID)

	_, err = generate(tokens["p1"], "p2")
	require.ErrorContains(t, err, "Permission denied")
	_, err = generate(root, "p9")
	require.ErrorContains(t, err, acl.ErrPartitionNotFound.Error())
	_, err = generate(root, "*")
	require.Equal(t, codes.InvalidArgument, grpcstatus.Code(err))
	_, err = client.Establish(withToken(t, root), &pbpeering.EstablishRequest{PeerName: "east", Partition: "p_1"})
	require.Equal(t, codes.InvalidArgument, grpcstatus.Code(err))

	list := func(token, partition string) []string {
		t.Helper()
		resp, listErr := client.PeeringList(withToken(t, token), &pbpeering.PeeringListRequest{Partition: partition})
		require.NoError(t, listErr)
		ids := make([]string, 0, len(resp.Peerings))
		for _, p := range resp.Peerings {
			ids = append(ids, p.ID)
		}
		return ids
	}
	require.Equal(t, []string{inDefault.PeerID}, list(root, "default"))
	require.Equal(t, []string{inP1.PeerID}, list(root, "p1"))
	require.ElementsMatch(t, []string{inDefault.PeerID, inP1.PeerID, inP2.PeerID}, list(root, "*"))
	require.Equal(t, []string{inP1.PeerID}, list(tokens["p1"], "*"), "the wildcard gives only the peerings that the token can read")
	_, err = client.PeeringRead(withToken(t, tokens["p1"]), &pbpeering.PeeringReadRequest{Name: "east", Partition: "default"})
	require.ErrorContains(t, err, "Permission denied")
	_, err = client.PeeringDelete(withToken(t, tokens["p1"]), &pbpeering.PeeringDeleteRequest{Name: "east", Partition: "Default"})
	require.ErrorContains(t, err, "Permission denied", "the name default is not the partition of the token")

	// A partition delete also deletes its peerings, and only these.
	_, err = testPartitionApply(codec, root, structs.PartitionOpDelete, &structs.Partition{Name: "p1"})
	require.NoError(t, err)
	retry.Run(t, func(r *retry.R) {
		_, p, getErr := srv.fsm.State().PartitionGet(nil, "p1")
		require.NoError(r, getErr)
		require.Nil(r, p)
	})
	require.ElementsMatch(t, []string{inDefault.PeerID, inP2.PeerID}, list(root, "*"))
}

// TestPeering_Partition_Replication checks the import of a service that the
// partition p1 exports to a peer. The service goes into the partition of the
// dialer. The trust bundle names p1 (ADR-0025 batch 7e).
func TestPeering_Partition_Replication(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	root := TestDefaultInitialManagementToken
	acceptor, acceptorClient := testPeeringServer(t, "dc1")
	dialer, dialerClient := testPeeringServer(t, "dc2")
	applyPartition := func(srv *Server, op structs.PartitionOp, name string) {
		t.Helper()
		args := structs.PartitionApplyRequest{
			Datacenter: srv.config.Datacenter, Op: op, Partition: structs.Partition{Name: name},
			WriteRequest: structs.WriteRequest{Token: root},
		}
		var out structs.Partition
		require.NoError(t, srv.RPC(t.Context(), "Partition.Apply", &args, &out))
	}
	applyPartition(acceptor, structs.PartitionOpUpsert, "p1")
	applyPartition(dialer, structs.PartitionOpUpsert, "p2")
	p1, p2 := structs.DefaultEnterpriseMetaInPartition("p1"), structs.DefaultEnterpriseMetaInPartition("p2")
	register := func(partition, service string) {
		t.Helper()
		args := structs.RegisterRequest{
			Datacenter: "dc1", Node: "node1", Address: "10.0.0.1",
			EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(partition),
			Service: &structs.NodeService{
				Service: service, Port: 80, Connect: structs.ServiceConnect{Native: true},
				EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(partition),
			},
			WriteRequest: structs.WriteRequest{Token: root},
		}
		var out struct{}
		require.NoError(t, acceptor.RPC(t.Context(), "Catalog.Register", &args, &out))
	}
	register("p1", "web")
	register("", "db")
	exports := &structs.ExportedServicesConfigEntry{
		Name: "p1", EnterpriseMeta: *p1,
		Services: []structs.ExportedService{{Name: "*", Consumers: []structs.ServiceConsumer{{Peer: "dialer"}}}},
	}
	var applied bool
	require.NoError(t, acceptor.RPC(t.Context(), "ConfigEntry.Apply", &structs.ConfigEntryRequest{
		Datacenter: "dc1", Op: structs.ConfigEntryUpsert, Entry: exports, WriteRequest: structs.WriteRequest{Token: root},
	}, &applied))

	resp, err := acceptorClient.GenerateToken(withToken(t, root), &pbpeering.GenerateTokenRequest{PeerName: "dialer", Partition: "p1"})
	require.NoError(t, err)
	encoded := resp.PeeringToken
	_, err = dialerClient.Establish(withToken(t, root), &pbpeering.EstablishRequest{PeerName: "acceptor", PeeringToken: encoded, Partition: "p2"})
	require.NoError(t, err)

	st := dialer.fsm.State()
	retry.Run(t, func(r *retry.R) {
		_, nodes, readErr := st.CheckServiceNodes(nil, "web", p2, "acceptor")
		require.NoError(r, readErr)
		require.NotEmpty(r, nodes)
		_, bundle, readErr := st.PeeringTrustBundleRead(nil, state.Query{Value: "acceptor", EnterpriseMeta: *p2})
		require.NoError(r, readErr)
		require.NotNil(r, bundle)
		require.Equal(r, "p1", bundle.ExportedPartition)
	})
	_, nodes, err := st.CheckServiceNodes(nil, "web", structs.DefaultEnterpriseMetaInDefaultPartition(), "acceptor")
	require.NoError(t, err)
	require.Empty(t, nodes, "the import goes only into the partition of the peering")
	_, nodes, err = st.CheckServiceNodes(nil, "db", p2, "acceptor")
	require.NoError(t, err)
	require.Empty(t, nodes, "the wildcard of p1 does not export a service of default")

	// The delete of p2 also deletes the imported data.
	applyPartition(dialer, structs.PartitionOpDelete, "p2")
	retry.Run(t, func(r *retry.R) {
		_, p, getErr := st.PartitionGet(nil, "p2")
		require.NoError(r, getErr)
		require.Nil(r, p)
	})
	_, nodes, err = st.CheckServiceNodes(nil, "web", p2, "acceptor")
	require.NoError(t, err)
	require.Empty(t, nodes)
}

// TestPeering_Namespace_Replication checks the import of a service of the
// namespace team-a. The importer has no namespace team-a, because a namespace
// of a peer is not a local namespace (ADR-0025 batch 8b).
func TestPeering_Namespace_Replication(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	root := TestDefaultInitialManagementToken
	acceptor, acceptorClient := testPeeringServer(t, "dc1")
	dialer, dialerClient := testPeeringServer(t, "dc2")
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	write := structs.WriteRequest{Token: root}
	applyNamespace := func(srv *Server, op structs.NamespaceOp) {
		t.Helper()
		args := structs.NamespaceApplyRequest{Datacenter: srv.config.Datacenter, Op: op, Namespace: structs.Namespace{Name: "team-a"}, WriteRequest: write}
		var out structs.Namespace
		require.NoError(t, srv.RPC(t.Context(), "Namespace.Apply", &args, &out))
	}
	applyNamespace(acceptor, structs.NamespaceOpUpsert)
	var ignored struct{}
	require.NoError(t, acceptor.RPC(t.Context(), "Catalog.Register", &structs.RegisterRequest{
		Datacenter: "dc1", Node: "node1", Address: "10.0.0.1", WriteRequest: write,
		Service: &structs.NodeService{Service: "web", Port: 80, Connect: structs.ServiceConnect{Native: true}, EnterpriseMeta: teamA},
	}, &ignored))
	var applied bool
	require.NoError(t, acceptor.RPC(t.Context(), "ConfigEntry.Apply", &structs.ConfigEntryRequest{
		Datacenter: "dc1", Op: structs.ConfigEntryUpsert, WriteRequest: write,
		Entry: &structs.ExportedServicesConfigEntry{Name: "default", Services: []structs.ExportedService{
			{Name: "web", Namespace: "team-a", Consumers: []structs.ServiceConsumer{{Peer: "dialer"}}},
		}},
	}, &applied))
	resp, err := acceptorClient.GenerateToken(withToken(t, root), &pbpeering.GenerateTokenRequest{PeerName: "dialer"})
	require.NoError(t, err)
	encoded := resp.PeeringToken
	_, err = dialerClient.Establish(withToken(t, root), &pbpeering.EstablishRequest{PeerName: "acceptor", PeeringToken: encoded})
	require.NoError(t, err)

	imported := func(r require.TestingT, entMeta acl.EnterpriseMeta) int {
		_, nodes, readErr := dialer.fsm.State().CheckServiceNodes(nil, "web", &entMeta, "acceptor")
		require.NoError(r, readErr)
		return len(nodes)
	}
	retry.Run(t, func(r *retry.R) { require.Equal(r, 1, imported(r, teamA)) })
	require.Zero(t, imported(t, acl.EnterpriseMeta{}), "the service is not in the namespace default")

	// A token of a local service can read the imported service.
	reader, err := upsertTestTokenWithPolicyRules(rpcClient(t, dialer), root, "dc2", `service: "api": policy: "write"`)
	require.NoError(t, err)
	query := structs.ServiceSpecificRequest{
		Datacenter: "dc2", ServiceName: "web", PeerName: "acceptor", EnterpriseMeta: teamA,
		QueryOptions: structs.QueryOptions{Token: reader.SecretID},
	}
	var found structs.IndexedCheckServiceNodes
	require.NoError(t, dialer.RPC(t.Context(), "Health.ServiceNodes", &query, &found))
	require.Len(t, found.Nodes, 1)
	require.Equal(t, "team-a", found.Nodes[0].Service.NamespaceOrDefault())
	query.PeerName = ""
	require.ErrorContains(t, dialer.RPC(t.Context(), "Health.ServiceNodes", &query, &found), acl.ErrNamespaceNotFound.Error())

	// The delete of a local namespace keeps the data of the peer.
	applyNamespace(dialer, structs.NamespaceOpUpsert)
	applyNamespace(dialer, structs.NamespaceOpDelete)
	retry.Run(t, func(r *retry.R) {
		_, ns, getErr := dialer.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, getErr)
		require.Nil(r, ns)
	})
	require.Equal(t, 1, imported(t, teamA))

	// The importer deletes the service when the exporter deletes it.
	require.NoError(t, acceptor.RPC(t.Context(), "Catalog.Deregister", &structs.DeregisterRequest{
		Datacenter: "dc1", Node: "node1", ServiceID: "web", EnterpriseMeta: teamA, WriteRequest: write,
	}, &ignored))
	retry.Run(t, func(r *retry.R) { require.Zero(r, imported(r, teamA)) })
}
