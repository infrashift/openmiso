// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"net/http"

	"github.com/infrashift/openmiso/acl"
)

// validateRequestPartition refuses a request for a partition that is not the
// partition of the agent. It writes the 400 response and gives false
// (ADR-0025 step 6).
func (s *HTTPHandlers) validateRequestPartition(resp http.ResponseWriter, entMeta *acl.EnterpriseMeta) bool {
	agentPartition := s.agent.AgentEnterpriseMeta().PartitionOrDefault()
	if acl.EqualPartitions(agentPartition, entMeta.PartitionOrDefault()) {
		return true
	}
	resp.WriteHeader(http.StatusBadRequest)
	if _, err := fmt.Fprintf(resp, "the agent is in the partition %q, not in the partition %q",
		acl.PartitionOrDefault(agentPartition), entMeta.PartitionOrDefault()); err != nil {
		s.agent.logger.Debug("cannot write the response", "error", err)
	}
	return false
}

// defaultMetaPartitionToAgent puts a request with no partition into the
// partition of the agent (ADR-0025 step 6).
func (s *HTTPHandlers) defaultMetaPartitionToAgent(entMeta *acl.EnterpriseMeta) {
	if entMeta.PartitionOrEmpty() == "" {
		entMeta.OverridePartition(s.agent.AgentEnterpriseMeta().PartitionOrEmpty())
	}
}
