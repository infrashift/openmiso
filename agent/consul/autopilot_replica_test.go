// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"
	"time"

	"github.com/hashicorp/raft"
	autopilot "github.com/hashicorp/raft-autopilot"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestReplicaPromoter checks the changes of one round. The name of a server
// tells its role: "v" is a voter and "r" is a read replica.
func TestReplicaPromoter(t *testing.T) {
	server := func(state autopilot.RaftState, healthy bool) *autopilot.ServerState {
		return &autopilot.ServerState{State: state, Health: autopilot.ServerHealth{Healthy: healthy, StableSince: time.Now().Add(-time.Hour)}}
	}
	leader, voter, nonVoter := autopilot.RaftLeader, autopilot.RaftVoter, autopilot.RaftNonVoter
	for name, tc := range map[string]struct {
		servers map[raft.ServerID]*autopilot.ServerState
		leader  raft.ServerID
		want    autopilot.RaftChanges
	}{
		"promote only the server that is not a replica": {
			servers: map[raft.ServerID]*autopilot.ServerState{"v1": server(leader, true), "v2": server(nonVoter, true), "r1": server(nonVoter, true)},
			leader:  "v1", want: autopilot.RaftChanges{Promotions: []raft.ServerID{"v2"}},
		},
		"demote one replica in a round": {
			servers: map[raft.ServerID]*autopilot.ServerState{"v1": server(leader, true), "r1": server(voter, true), "r2": server(voter, true)},
			leader:  "v1", want: autopilot.RaftChanges{Demotions: []raft.ServerID{"r1"}},
		},
		"demote a failed replica": {
			servers: map[raft.ServerID]*autopilot.ServerState{"v1": server(leader, true), "v2": server(voter, true), "r1": server(voter, false)},
			leader:  "v1", want: autopilot.RaftChanges{Demotions: []raft.ServerID{"r1"}},
		},
		"keep the vote that the quorum needs": {
			servers: map[raft.ServerID]*autopilot.ServerState{"v1": server(leader, true), "v2": server(voter, false), "r1": server(voter, true)},
			leader:  "v1",
		},
		"move the leadership away from a replica": {
			servers: map[raft.ServerID]*autopilot.ServerState{"r1": server(leader, true), "v1": server(voter, false), "v2": server(voter, true), "r2": server(voter, true)},
			leader:  "r1", want: autopilot.RaftChanges{Leader: "v2"},
		},
		"keep the votes when no other server can lead": {
			servers: map[raft.ServerID]*autopilot.ServerState{"r1": server(leader, true), "r2": server(voter, true), "v1": server(nonVoter, false)},
			leader:  "r1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			types := make(map[raft.ServerID]autopilot.NodeType)
			for id, srv := range tc.servers {
				types[id] = autopilot.NodeVoter
				if id[0] == 'r' {
					types[id] = nodeReadReplica
				}
				srv.Server = autopilot.Server{ID: id, NodeType: types[id]}
			}
			state := &autopilot.State{Servers: tc.servers, Leader: tc.leader}
			promoter := &replicaPromoter{}
			require.Equal(t, types, promoter.GetNodeTypes(&autopilot.Config{}, state))
			got := promoter.CalculatePromotionsAndDemotions(&autopilot.Config{}, state)
			require.ElementsMatch(t, tc.want.Promotions, got.Promotions)
			require.Equal(t, tc.want.Demotions, got.Demotions)
			require.Equal(t, tc.want.Leader, got.Leader)
		})
	}
	require.False(t, (&replicaPromoter{}).IsPotentialVoter(nodeReadReplica))
}

func fastAutopilot(c *Config) {
	c.Bootstrap = false
	c.AutopilotConfig.ServerStabilizationTime = 100 * time.Millisecond
	c.ServerHealthInterval = 50 * time.Millisecond
	c.AutopilotInterval = 100 * time.Millisecond
}

func suffrageOf(t require.TestingT, from, of *Server) raft.ServerSuffrage {
	future := from.raft.GetConfiguration()
	require.NoError(t, future.Error())
	for _, member := range future.Configuration().Servers {
		if member.ID == of.config.RaftConfig.LocalID {
			return member.Suffrage
		}
	}
	require.Fail(t, "the server is not in the raft configuration")
	return raft.Nonvoter
}

// TestAutopilot_ReadReplica checks a read replica in a cluster: it gets the
// data, gives stale reads, forwards writes, and never gets a vote.
func TestAutopilot_ReadReplica(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	_, s1 := testServerWithConfig(t, fastAutopilot, func(c *Config) { c.Bootstrap = true })
	testrpc.WaitForLeader(t, s1.RPC, "dc1")
	_, replica := testServerWithConfig(t, fastAutopilot, func(c *Config) { c.ReadReplica = true })
	joinLAN(t, replica, s1)
	retry.Run(t, func(r *retry.R) { r.Check(wantRaft([]*Server{s1, replica})) })
	// A server that joins later becomes a voter, so autopilot did promotions.
	_, s2 := testServerWithConfig(t, fastAutopilot)
	joinLAN(t, s2, s1)
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.Equal(r, raft.Voter, suffrageOf(r, s1, s2)) })
	require.Equal(t, raft.Nonvoter, suffrageOf(t, s1, replica))

	retry.Run(t, func(r *retry.R) {
		state := s1.autopilot.GetState()
		require.NotNil(r, state)
		require.Len(r, state.Voters, 2)
		srv := state.Servers[replica.config.RaftConfig.LocalID]
		require.NotNil(r, srv)
		require.Equal(r, nodeReadReplica, srv.Server.NodeType)
		require.True(r, srv.Health.Healthy)
	})

	// The replica forwards the write to the leader, and then has the data.
	write := structs.KVSRequest{Datacenter: "dc1", Op: api.KVSet, DirEnt: structs.DirEntry{Key: "k", Value: []byte("v")}}
	var ok bool
	require.NoError(t, replica.RPC(t.Context(), "KVS.Apply", &write, &ok))
	retry.Run(t, func(r *retry.R) {
		read := structs.KeyRequest{Datacenter: "dc1", Key: "k", QueryOptions: structs.QueryOptions{AllowStale: true}}
		var out structs.IndexedDirEntries
		require.NoError(r, replica.RPC(t.Context(), "KVS.Get", &read, &out))
		require.Len(r, out.Entries, 1)
	})
	require.False(t, replica.IsLeader())

	// Autopilot removes a failed replica, and the voters stay.
	require.NoError(t, replica.Shutdown())
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { r.Check(wantRaft([]*Server{s1, s2})) })
}

// TestAutopilot_VoterBecomesReplica restarts a voter as a read replica, and
// then as a voter again.
func TestAutopilot_VoterBecomesReplica(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	_, s1 := testServerWithConfig(t, fastAutopilot, func(c *Config) { c.Bootstrap = true })
	testrpc.WaitForLeader(t, s1.RPC, "dc1")
	_, s2 := testServerWithConfig(t, fastAutopilot)
	joinLAN(t, s2, s1)
	_, s3 := testServerWithConfig(t, fastAutopilot)
	joinLAN(t, s3, s1)
	for _, s := range []*Server{s2, s3} {
		retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.Equal(r, raft.Voter, suffrageOf(r, s1, s)) })
	}

	current := s3
	for _, step := range []struct {
		replica bool
		want    raft.ServerSuffrage
	}{{true, raft.Nonvoter}, {false, raft.Voter}} {
		old := current.config
		require.NoError(t, current.Shutdown())
		_, next := testServerWithConfig(t, fastAutopilot, func(c *Config) {
			c.ReadReplica = step.replica
			c.DataDir, c.NodeID, c.NodeName = old.DataDir, old.NodeID, old.NodeName
			// A restart keeps the addresses. Serf refuses a known name with a
			// new address.
			c.RPCAddr, c.RPCAdvertise = old.RPCAddr, old.RPCAdvertise
			c.SerfLANConfig.MemberlistConfig.BindPort = old.SerfLANConfig.MemberlistConfig.BindPort
			c.SerfLANConfig.MemberlistConfig.AdvertisePort = old.SerfLANConfig.MemberlistConfig.AdvertisePort
			c.SerfWANConfig.MemberlistConfig.BindPort = old.SerfWANConfig.MemberlistConfig.BindPort
			c.SerfWANConfig.MemberlistConfig.AdvertisePort = old.SerfWANConfig.MemberlistConfig.AdvertisePort
		})
		joinLAN(t, next, s1)
		retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.Equal(r, step.want, suffrageOf(r, s1, next)) })
		current = next
	}
	require.True(t, s1.IsLeader())
}
