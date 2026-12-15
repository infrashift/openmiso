// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"github.com/hashicorp/serf/serf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// serfMemberFillAuthzContext sets the partition of the member in ctx
// (ADR-0025). The tag "ap" of the member has the partition.
func serfMemberFillAuthzContext(m *serf.Member, ctx *acl.AuthorizerContext) {
	structs.NodeEnterpriseMetaInPartition(m.Tags["ap"]).FillAuthzContext(ctx)
}

// agentServiceFillAuthzContext sets the partition and the namespace of the
// service in ctx (ADR-0024, ADR-0025).
func agentServiceFillAuthzContext(s *api.AgentService, ctx *acl.AuthorizerContext) {
	entMeta := acl.NewEnterpriseMetaWithPartition(s.Partition, s.Namespace)
	entMeta.FillAuthzContext(ctx)
}
