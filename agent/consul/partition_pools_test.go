// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"os"
	"testing"

	"github.com/hashicorp/memberlist"
	"github.com/hashicorp/serf/serf"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/metadata"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

func TestGossipLabel(t *testing.T) {
	t.Parallel()
	require.Empty(t, gossipLabel(""))
	require.Empty(t, gossipLabel("Default"))
	require.Equal(t, "partition:p1", gossipLabel("P1"))
}

func TestPartitionSerfConfig(t *testing.T) {
	t.Parallel()
	base := DefaultConfig().SerfLANConfig
	base.Tags = map[string]string{"role": "miso"}
	base.KeyringFile = "/data/serf/local.keyring"
	keyring, err := memberlist.NewKeyring(nil, make([]byte, 32))
	require.NoError(t, err)
	base.MemberlistConfig.Keyring = keyring
	conf := partitionSerfConfig(base)
	conf.Tags = map[string]string{"ap": "p1"}
	conf.MemberlistConfig.BindPort = 1
	require.NotContains(t, base.Tags, "ap", "the copy has its own tags")
	require.NotEqual(t, 1, base.MemberlistConfig.BindPort, "the copy has its own memberlist configuration")
	require.Empty(t, conf.KeyringFile, "only the pool of default writes the keyring file")
	require.Same(t, keyring, conf.MemberlistConfig.Keyring, "the pools share the keyring")
}

// TestServer_PartitionPools checks the LAN pool of a partition (ADR-0025
// step 6). Each server starts the pool, and the pools of the servers join.
// DisableGossip and a delete stop the pool.
func TestServer_PartitionPools(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	dir1, s1 := testServerDCBootstrap(t, "dc1", true)
	dir2, s2 := testServerDCBootstrap(t, "dc1", false)
	t.Cleanup(func() {
		for _, srv := range []*Server{s1, s2} {
			if err := srv.Shutdown(); err != nil {
				t.Logf("cannot stop the server: %v", err)
			}
		}
		for _, dir := range []string{dir1, dir2} {
			if err := os.RemoveAll(dir); err != nil {
				t.Logf("cannot remove the data directory: %v", err)
			}
		}
	})
	joinLAN(t, s2, s1)
	testrpc.WaitForLeader(t, s1.RPC, "dc1")

	upsert := func(p structs.Partition) {
		t.Helper()
		upsertTestPartition(t, s1, p)
	}
	upsert(structs.Partition{Name: "p1"})

	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	retry.Run(t, func(r *retry.R) {
		for _, srv := range []*Server{s1, s2} {
			members, err := srv.LANMembers(LANMemberFilter{Partition: "p1"})
			require.NoError(r, err)
			require.Len(r, members, 2, "the pools of the two servers join")
			for _, m := range members {
				require.Equal(r, "p1", m.Tags["ap"])
			}
		}
	})
	members, err := s1.LANMembers(LANMemberFilter{})
	require.NoError(t, err)
	require.Len(t, members, 2)
	for _, m := range members {
		require.Empty(t, m.Tags["ap"], "the pool of default does not change")
	}
	_, err = s1.JoinLAN(nil, &p1)
	require.NoError(t, err, "a join selects the pool of the partition")

	upsert(structs.Partition{Name: "p1", DisableGossip: true})
	retry.Run(t, func(r *retry.R) {
		for _, srv := range []*Server{s1, s2} {
			_, poolErr := srv.LANMembers(LANMemberFilter{Partition: "p1"})
			require.ErrorIs(r, poolErr, acl.ErrPartitionNotFound, "DisableGossip stops the pool")
		}
	})

	upsert(structs.Partition{Name: "p1"})
	retry.Run(t, func(r *retry.R) {
		_, poolErr := s2.LANMembers(LANMemberFilter{Partition: "p1"})
		require.NoError(r, poolErr)
	})
	var ignored structs.Partition
	del := structs.PartitionApplyRequest{Datacenter: "dc1", Op: structs.PartitionOpDelete, Partition: structs.Partition{Name: "p1"}}
	require.NoError(t, s1.RPC(t.Context(), "Partition.Apply", &del, &ignored))
	retry.Run(t, func(r *retry.R) {
		for _, srv := range []*Server{s1, s2} {
			_, poolErr := srv.LANMembers(LANMemberFilter{Partition: "p1"})
			require.ErrorIs(r, poolErr, acl.ErrPartitionNotFound, "a delete stops the pool")
		}
	})
}

// upsertTestPartition writes p through the Partition endpoint of srv.
func upsertTestPartition(t *testing.T, srv *Server, p structs.Partition) {
	t.Helper()
	var out structs.Partition
	args := structs.PartitionApplyRequest{Datacenter: "dc1", Op: structs.PartitionOpUpsert, Partition: p}
	require.NoError(t, srv.RPC(t.Context(), "Partition.Apply", &args, &out))
}

// TestServer_PartitionCatalog checks the catalog of a partition (ADR-0025
// step 6). A client of the partition joins the LAN port of a server. The
// leader puts the client into the catalog of the partition only. The
// client finds the servers in its pool. The leader deregisters the client
// when it leaves.
func TestServer_PartitionCatalog(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	dir1, s1 := testServerDCBootstrap(t, "dc1", true)
	dir2, c1 := testClientWithConfig(t, func(c *Config) {
		c.Datacenter = "dc1"
		c.NodeName = "client-p1"
		c.Partition = "p1"
	})
	t.Cleanup(func() {
		if err := c1.Shutdown(); err != nil {
			t.Logf("cannot stop the client: %v", err)
		}
		if err := s1.Shutdown(); err != nil {
			t.Logf("cannot stop the server: %v", err)
		}
		for _, dir := range []string{dir1, dir2} {
			if err := os.RemoveAll(dir); err != nil {
				t.Logf("cannot remove the data directory: %v", err)
			}
		}
	})
	testrpc.WaitForLeader(t, s1.RPC, "dc1")
	upsertTestPartition(t, s1, structs.Partition{Name: "p1"})
	retry.Run(t, func(r *retry.R) {
		_, poolErr := s1.lanPoolOf("p1")
		require.NoError(r, poolErr)
	})

	p1 := structs.NodeEnterpriseMetaInPartition("p1")
	_, err := c1.JoinLAN([]string{joinAddrLAN(s1)}, p1)
	require.NoError(t, err)

	st := s1.fsm.State()
	retry.Run(t, func(r *retry.R) {
		_, node, nodeErr := st.GetNode("client-p1", p1, "")
		require.NoError(r, nodeErr)
		require.NotNil(r, node, "the client is in the catalog of the partition")
		_, checks, checkErr := st.NodeChecks(nil, "client-p1", p1, "")
		require.NoError(r, checkErr)
		require.Len(r, checks, 1)
		require.Equal(r, structs.SerfCheckID, checks[0].CheckID)
	})
	_, node, err := st.GetNode("client-p1", structs.NodeEnterpriseMetaInDefaultPartition(), "")
	require.NoError(t, err)
	require.Nil(t, node, "the client is not in the catalog of default")
	_, nodes, err := st.Nodes(nil, p1, "")
	require.NoError(t, err)
	require.Len(t, nodes, 1, "the servers are not in the catalog of the partition")

	retry.Run(t, func(r *retry.R) {
		var out struct{}
		require.NoError(r, c1.RPC(t.Context(), "Status.Ping", struct{}{}, &out), "the client finds the servers in its pool")
	})

	require.NoError(t, c1.Leave())
	retry.Run(t, func(r *retry.R) {
		_, node, nodeErr := st.GetNode("client-p1", p1, "")
		require.NoError(r, nodeErr)
		require.Nil(r, node, "the leader deregisters a client that leaves")
	})
}

func TestReconcilablePoolMember(t *testing.T) {
	t.Parallel()
	client := func(ap string) serf.Member {
		return serf.Member{Name: "c", Tags: map[string]string{"role": "node", "dc": "dc1", "ap": ap}}
	}
	server := serf.Member{Name: "s", Tags: map[string]string{
		"role": metadata.ServerRole, "dc": "dc1", "ap": "p1",
	}}
	require.True(t, reconcilablePoolMember(client(""), ""))
	require.False(t, reconcilablePoolMember(client("p1"), ""), "a member of p1 is not in the catalog of default")
	require.True(t, reconcilablePoolMember(client("p1"), "p1"))
	require.False(t, reconcilablePoolMember(client("p2"), "p1"))
	require.False(t, reconcilablePoolMember(server, "p1"), "a server is only in the catalog of default")
}
