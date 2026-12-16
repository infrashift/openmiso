// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"slices"

	autopilot "github.com/hashicorp/raft-autopilot"
	"github.com/infrashift/openmiso/api"
)

// autopilotToAPIServerEnterprise tells if the server is a read replica
// (ADR-0027).
func autopilotToAPIServerEnterprise(_ *autopilot.ServerState, srv *api.AutopilotServer) {
	srv.ReadReplica = srv.NodeType == api.AutopilotTypeReadReplica
}

// autopilotToAPIStateEnterprise lists the read replicas in the order of their
// IDs.
func autopilotToAPIStateEnterprise(state *autopilot.State, apiState *api.AutopilotState) {
	for id := range apiState.Servers {
		if apiState.Servers[id].ReadReplica {
			apiState.ReadReplicas = append(apiState.ReadReplicas, id)
		}
	}
	slices.Sort(apiState.ReadReplicas)

	// without the enterprise features there is no different between these two and we don't want to
	// alarm anyone by leaving this as the zero value.
	apiState.OptimisticFailureTolerance = state.FailureTolerance
}
