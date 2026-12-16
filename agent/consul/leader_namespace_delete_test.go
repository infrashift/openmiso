// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/hashicorp/raft"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// fillTestNamespace writes one object of each kind into the namespace of
// entMeta. In a partition other than default, the service and the session
// are on the node "node-<partition>" of the partition.
func fillTestNamespace(t *testing.T, srv *Server, codec rpc.ClientCodec, token string, entMeta acl.EnterpriseMeta) {
	t.Helper()
	node := srv.config.NodeName
	if p := entMeta.PartitionOrEmpty(); p != "" {
		node = "node-" + p
	}

	reg := structs.RegisterRequest{
		Datacenter: "dc1", Node: node, Address: "127.0.0.1",
		Service:        &structs.NodeService{ID: "web", Service: "web", Port: 80, EnterpriseMeta: entMeta},
		Check:          &structs.HealthCheck{CheckID: "web-alive", Name: "web-alive", ServiceID: "web", EnterpriseMeta: entMeta},
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(entMeta.PartitionOrEmpty(), ""),
		WriteRequest:   structs.WriteRequest{Token: token},
	}
	var ignored struct{}
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Catalog.Register", &reg, &ignored))

	sess := structs.SessionRequest{
		Datacenter: "dc1", Op: structs.SessionCreate,
		Session:      structs.Session{Node: node, EnterpriseMeta: entMeta},
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var sessionID string
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Session.Apply", &sess, &sessionID))

	kv := structs.KVSRequest{
		Datacenter:   "dc1",
		Op:           api.KVSet,
		DirEnt:       structs.DirEntry{Key: "app/config", Value: []byte("v"), EnterpriseMeta: entMeta},
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var kvOK bool
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "KVS.Apply", &kv, &kvOK))

	for _, entry := range []structs.ConfigEntry{
		&structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "web", Protocol: "http", EnterpriseMeta: entMeta},
		&structs.ServiceRouterConfigEntry{Kind: structs.ServiceRouter, Name: "web", EnterpriseMeta: entMeta},
	} {
		req := structs.ConfigEntryRequest{Datacenter: "dc1", Entry: entry, WriteRequest: structs.WriteRequest{Token: token}}
		var ok bool
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "ConfigEntry.Apply", &req, &ok))
	}

	_, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, token, "dc1", `key_prefix: "": policy: "read"`, &entMeta)
	require.NoError(t, err)
	m := structs.ACLAuthMethod{
		Name: "login", Type: "testing", EnterpriseMeta: entMeta,
		Config: map[string]interface{}{"SessionID": testauth.StartSession()},
	}
	method := structs.ACLAuthMethodSetRequest{Datacenter: "dc1", AuthMethod: m, WriteRequest: structs.WriteRequest{Token: token}}
	var outMethod structs.ACLAuthMethod
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.AuthMethodSet", &method, &outMethod))
	rule := structs.ACLBindingRuleSetRequest{
		Datacenter: "dc1",
		BindingRule: structs.ACLBindingRule{
			AuthMethod: "login", BindType: structs.BindingRuleBindTypeService, BindName: "web", EnterpriseMeta: entMeta,
		},
		WriteRequest: structs.WriteRequest{Token: token},
	}
	var outRule structs.ACLBindingRule
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.BindingRuleSet", &rule, &outRule))
}

// namespaceDataCount gives the number of objects of the namespace of
// entMeta in the state store.
func namespaceDataCount(t require.TestingT, srv *Server, entMeta *acl.EnterpriseMeta) int {
	st := srv.fsm.State()
	_, services, err := st.ServiceDump(nil, "", false, entMeta, "")
	require.NoError(t, err)
	_, sessions, err := st.SessionList(nil, entMeta)
	require.NoError(t, err)
	_, entries, err := st.KVSList(nil, "", entMeta)
	require.NoError(t, err)
	_, configs, err := st.ConfigEntries(nil, entMeta)
	require.NoError(t, err)
	_, tokens, err := st.ACLTokenListWithParameters(nil, &state.ACLTokenListParameters{Local: true, Global: true, EnterpriseMeta: entMeta})
	require.NoError(t, err)
	_, policies, err := st.ACLPolicyList(nil, entMeta)
	require.NoError(t, err)
	_, methods, err := st.ACLAuthMethodList(nil, entMeta)
	require.NoError(t, err)
	_, rules, err := st.ACLBindingRuleList(nil, "", entMeta)
	require.NoError(t, err)
	return len(services) + len(sessions) + len(entries) + len(configs) + len(tokens) + len(policies) + len(methods) + len(rules)
}

func TestLeader_NamespaceDeletion(t *testing.T) {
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
		fillTestNamespace(t, srv, codec, root, structs.NewEnterpriseMetaInDefaultPartition(name))
	}
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	teamB := structs.NewEnterpriseMetaInDefaultPartition("team-b")
	before := namespaceDataCount(t, srv, &teamB)
	require.Positive(t, before)

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpDelete, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	require.ErrorContains(t, testKVSet(codec, root, "team-a", "new"), acl.ErrNamespaceBeingDeleted.Error())

	retry.Run(t, func(r *retry.R) {
		_, ns, getErr := srv.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, getErr)
		require.Nil(r, ns, "the leader deletes the namespace when no data stays")
	})
	require.Zero(t, namespaceDataCount(t, srv, &teamA))
	require.Equal(t, before, namespaceDataCount(t, srv, &teamB), "the data of other namespaces stays")

	_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err, "the name can be used again")
}

func TestConfigEntryDeleteRank(t *testing.T) {
	t.Parallel()
	entries := []structs.ConfigEntry{
		&structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "a"},
		&structs.ServiceResolverConfigEntry{Kind: structs.ServiceResolver, Name: "a"},
		&structs.ServiceRouterConfigEntry{Kind: structs.ServiceRouter, Name: "a"},
		&structs.ServiceIntentionsConfigEntry{Kind: structs.ServiceIntentions, Name: "a"},
		&structs.ProxyConfigEntry{Kind: structs.ProxyDefaults, Name: structs.ProxyConfigGlobal},
	}
	require.True(t, configEntryDeleteRank(structs.ServiceRouter) < configEntryDeleteRank(structs.ServiceDefaults))
	kinds := make([]string, 0, len(entries))
	sortConfigEntriesForDelete(entries)
	for _, e := range entries {
		kinds = append(kinds, e.GetKind())
	}
	require.Equal(t, []string{structs.ServiceIntentions, structs.ServiceRouter, structs.ServiceResolver, structs.ServiceDefaults, structs.ProxyDefaults}, kinds)
}

// TestLeader_NamespaceDeletion_NewLeader checks that a new leader continues
// a namespace delete that the old leader did not finish (ADR-0024 end
// conditions). The old leader does not run its delete routine, so only the
// new leader can delete the data.
func TestLeader_NamespaceDeletion_NewLeader(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	servers := threeTestServers(t)
	codec := rpcClient(t, servers[0])
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	_, err := testNamespaceApply(codec, "", structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	require.NoError(t, testKVSet(codec, "", "team-a", "app/one"))
	require.NoError(t, testKVSet(codec, "", "team-a", "app/two"))

	oldLeader := leaderOf(t, servers)
	oldLeader.stopTenancyDeferredDeletion()
	_, err = testNamespaceApply(codec, "", structs.NamespaceOpDelete, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	retry.Run(t, func(r *retry.R) {
		_, ns, getErr := oldLeader.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, getErr)
		require.NotNil(r, ns)
		require.NotNil(r, ns.DeletedAt)
	})
	require.Positive(t, namespaceDataCount(t, oldLeader, &teamA), "the old leader does not delete the data")

	newLeader := moveTestLeadership(t, servers, oldLeader)
	retry.Run(t, func(r *retry.R) {
		_, ns, getErr := newLeader.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, getErr)
		require.Nil(r, ns, "the new leader deletes the data and the namespace")
	})
	require.Zero(t, namespaceDataCount(t, newLeader, &teamA))
}

// threeTestServers gives a cluster of three servers with a leader.
func threeTestServers(t *testing.T) []*Server {
	t.Helper()
	_, s1 := testServer(t)
	t.Cleanup(func() { require.NoError(t, s1.Shutdown()) })
	_, s2 := testServerDCBootstrap(t, "dc1", false)
	t.Cleanup(func() { require.NoError(t, s2.Shutdown()) })
	_, s3 := testServerDCBootstrap(t, "dc1", false)
	t.Cleanup(func() { require.NoError(t, s3.Shutdown()) })
	servers := []*Server{s1, s2, s3}
	joinLAN(t, s2, s1)
	joinLAN(t, s3, s1)
	testrpc.WaitForLeader(t, s1.RPC, "dc1")
	// A server can become the leader only after autopilot makes it a voter.
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) {
		future := leaderOf(r, servers).raft.GetConfiguration()
		require.NoError(r, future.Error())
		require.Len(r, future.Configuration().Servers, len(servers))
		for _, member := range future.Configuration().Servers {
			require.Equal(r, raft.Voter, member.Suffrage)
		}
	})
	return servers
}

// moveTestLeadership moves the leadership away from oldLeader and gives the
// new leader.
func moveTestLeadership(t *testing.T, servers []*Server, oldLeader *Server) *Server {
	t.Helper()
	require.NoError(t, oldLeader.raft.LeadershipTransfer().Error())
	var newLeader *Server
	retry.Run(t, func(r *retry.R) {
		newLeader = leaderOf(r, servers)
		require.NotSame(r, oldLeader, newLeader)
	})
	return newLeader
}

// TestLeader_PartitionDeletion_NewLeader checks that a new leader continues a
// partition delete that the old leader did not finish (ADR-0025 end
// conditions). The old leader does not run its delete routine.
func TestLeader_PartitionDeletion_NewLeader(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	servers := threeTestServers(t)
	codec := rpcClient(t, servers[0])
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	oldLeader := leaderOf(t, servers)
	// Each server must show that it supports partitions.
	retry.Run(t, func(r *retry.R) {
		_, err := testPartitionApply(codec, "", structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
		require.NoError(r, err)
	})
	_, err := testNamespaceApply(codec, "", structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a", Partition: "p1"})
	require.NoError(t, err)
	p1Default, p1TeamA := acl.NewEnterpriseMetaWithPartition("p1", ""), acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	for _, entMeta := range []acl.EnterpriseMeta{p1Default, p1TeamA} {
		reg := structs.RegisterRequest{
			Datacenter: "dc1", Node: "node-p1", Address: "198.18.0.1", EnterpriseMeta: p1Default,
			Service: &structs.NodeService{ID: "web", Service: "web", EnterpriseMeta: entMeta},
		}
		var ignored struct{}
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Catalog.Register", &reg, &ignored))
		kv := structs.KVSRequest{Datacenter: "dc1", Op: api.KVSet, DirEnt: structs.DirEntry{Key: "k", EnterpriseMeta: entMeta}}
		var ok bool
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "KVS.Apply", &kv, &ok))
	}

	oldLeader.stopTenancyDeferredDeletion()
	_, err = testPartitionApply(codec, "", structs.PartitionOpDelete, &structs.Partition{Name: "p1"})
	require.NoError(t, err)
	_, p, err := oldLeader.fsm.State().PartitionGet(nil, "p1")
	require.NoError(t, err)
	require.NotNil(t, p)
	require.True(t, p.IsDeleted())
	require.Positive(t, namespaceDataCount(t, oldLeader, &p1TeamA), "the old leader does not delete the data")

	newLeader := moveTestLeadership(t, servers, oldLeader)
	retry.Run(t, func(r *retry.R) {
		_, part, getErr := newLeader.fsm.State().PartitionGet(nil, "p1")
		require.NoError(r, getErr)
		require.Nil(r, part, "the new leader deletes the data and the partition")
	})
	require.Zero(t, namespaceDataCount(t, newLeader, &p1Default))
	require.Zero(t, namespaceDataCount(t, newLeader, &p1TeamA))
	_, nodes, err := newLeader.fsm.State().Nodes(nil, &p1Default, "")
	require.NoError(t, err)
	require.Empty(t, nodes)
}

// leaderOf gives the server of servers that is the leader.
func leaderOf(t require.TestingT, servers []*Server) *Server {
	for _, s := range servers {
		if s.IsLeader() {
			return s
		}
	}
	require.Fail(t, "no leader")
	return nil
}

// TestLeader_PartitionDeletion checks that the leader deletes the data of
// a partition with a delete request, and then the partition (ADR-0025
// step 5). The data of the other partitions stays.
func TestLeader_PartitionDeletion(t *testing.T) {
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

	for _, name := range []string{"p1", "p2"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
		_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a", Partition: name})
		require.NoError(t, err)
		fillTestNamespace(t, srv, codec, root, acl.NewEnterpriseMetaWithPartition(name, ""))
		fillTestNamespace(t, srv, codec, root, acl.NewEnterpriseMetaWithPartition(name, "team-a"))
	}
	p1Default := acl.NewEnterpriseMetaWithPartition("p1", "")
	p1TeamA := acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	p2TeamA := acl.NewEnterpriseMetaWithPartition("p2", "team-a")
	before := namespaceDataCount(t, srv, &p2TeamA)
	require.Positive(t, before)
	require.Positive(t, namespaceDataCount(t, srv, &p1Default))

	_, err := testPartitionApply(codec, root, structs.PartitionOpDelete, &structs.Partition{Name: "p1"})
	require.NoError(t, err)

	retry.Run(t, func(r *retry.R) {
		_, p, getErr := srv.fsm.State().PartitionGet(nil, "p1")
		require.NoError(r, getErr)
		require.Nil(r, p, "the leader deletes the partition when no data stays")
	})
	st := srv.fsm.State()
	require.Zero(t, namespaceDataCount(t, srv, &p1Default))
	require.Zero(t, namespaceDataCount(t, srv, &p1TeamA))
	_, nodes, err := st.Nodes(nil, &p1Default, "")
	require.NoError(t, err)
	require.Empty(t, nodes)
	_, ns, err := st.NamespaceGet(nil, "p1", "team-a")
	require.NoError(t, err)
	require.Nil(t, ns)
	require.Equal(t, before, namespaceDataCount(t, srv, &p2TeamA), "the data of other partitions stays")

	_, err = testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err, "the name can be used again")
}
