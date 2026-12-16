// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"slices"

	"github.com/hashicorp/raft"
	autopilot "github.com/hashicorp/raft-autopilot"
)

// nodeReadReplica is the type of a server that gets the data of the cluster
// but does not vote (ADR-0027). autopilotServerFromMetadata sets it.
const nodeReadReplica autopilot.NodeType = "read-replica"

// replicaPromoter makes each stable server a voter, but not a read replica. It
// also removes the vote of a server that became a read replica.
type replicaPromoter struct {
	autopilot.StablePromoter
}

// GetNodeTypes keeps the type of a read replica. All other servers are voters.
func (p *replicaPromoter) GetNodeTypes(c *autopilot.Config, s *autopilot.State) map[raft.ServerID]autopilot.NodeType {
	types := p.StablePromoter.GetNodeTypes(c, s)
	for id, srv := range s.Servers {
		if isReadReplica(srv) {
			types[id] = nodeReadReplica
		}
	}
	return types
}

// CalculatePromotionsAndDemotions gives the changes of one round. It demotes
// at most one voter, so that the next round uses the new state.
func (p *replicaPromoter) CalculatePromotionsAndDemotions(c *autopilot.Config, s *autopilot.State) autopilot.RaftChanges {
	changes := p.StablePromoter.CalculatePromotionsAndDemotions(c, s)
	changes.Promotions = slices.DeleteFunc(changes.Promotions, func(id raft.ServerID) bool {
		return isReadReplica(s.Servers[id])
	})

	successor, found := healthyVoter(s)
	if !found {
		// No other server can lead the cluster, so each vote stays.
		return changes
	}
	if leader := s.Servers[s.Leader]; leader != nil && isReadReplica(leader) {
		// The leader cannot remove its own vote safely. Move the leadership
		// first. A later round demotes the old leader.
		changes.Leader = successor
		return changes
	}
	if id, ok := nextDemotion(s); ok {
		changes.Demotions = []raft.ServerID{id}
	}
	return changes
}

func isReadReplica(srv *autopilot.ServerState) bool {
	return srv != nil && srv.Server.NodeType == nodeReadReplica
}

// healthyVoter gives the first healthy voter that is not a read replica.
func healthyVoter(s *autopilot.State) (raft.ServerID, bool) {
	for _, id := range sortedServerIDs(s) {
		srv := s.Servers[id]
		if srv.HasVotingRights() && srv.Health.Healthy && !isReadReplica(srv) {
			return id, true
		}
	}
	return "", false
}

// nextDemotion gives the first read replica that has a vote and that the
// cluster does not need. Without its vote, the healthy voters must be a
// majority of the voters.
func nextDemotion(s *autopilot.State) (raft.ServerID, bool) {
	voters, healthy := 0, 0
	for _, srv := range s.Servers {
		if !srv.HasVotingRights() {
			continue
		}
		voters++
		if srv.Health.Healthy {
			healthy++
		}
	}
	for _, id := range sortedServerIDs(s) {
		srv := s.Servers[id]
		if !isReadReplica(srv) || !srv.HasVotingRights() {
			continue
		}
		remaining := healthy
		if srv.Health.Healthy {
			remaining--
		}
		if remaining > (voters-1)/2 {
			return id, true
		}
	}
	return "", false
}

func sortedServerIDs(s *autopilot.State) []raft.ServerID {
	ids := make([]raft.ServerID, 0, len(s.Servers))
	for id := range s.Servers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
