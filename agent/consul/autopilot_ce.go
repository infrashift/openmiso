// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	autopilot "github.com/hashicorp/raft-autopilot"
	"github.com/infrashift/openmiso/agent/metadata"
)

// autopilotPromoter gives the promoter that knows read replicas (ADR-0027).
func (s *Server) autopilotPromoter() autopilot.Promoter {
	return &replicaPromoter{}
}

func (_ *Server) autopilotServerExt(_ *metadata.Server) interface{} {
	return nil
}
