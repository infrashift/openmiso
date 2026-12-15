// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// enterpriseAgent embeds fields that we only access in consul-enterprise builds
type enterpriseAgent struct{}

// fillAgentServiceEnterpriseMeta sets the partition and the namespace of s.
// The default values are "" (ADR-0024, ADR-0025).
func fillAgentServiceEnterpriseMeta(s *api.AgentService, entMeta *acl.EnterpriseMeta) {
	s.Partition, s.Namespace = entMeta.PartitionOrEmpty(), entMeta.NamespaceOrEmpty()
}

// fillHealthCheckEnterpriseMeta sets the partition and the namespace of c.
// The default values are "" (ADR-0024, ADR-0025).
func fillHealthCheckEnterpriseMeta(c *api.HealthCheck, entMeta *acl.EnterpriseMeta) {
	c.Partition, c.Namespace = entMeta.PartitionOrEmpty(), entMeta.NamespaceOrEmpty()
}

// initEnterprise is a noop stub for the func defined agent_ent.go
func (a *Agent) initEnterprise(consulCfg *consul.Config) error {
	return nil
}

// reloadEnterprise is a noop stub for the func defined agent_ent.go
func (a *Agent) reloadEnterprise(conf *config.RuntimeConfig) error {
	return nil
}

// enterpriseConsulConfig is a noop stub for the func defined in agent_ent.go
func enterpriseConsulConfig(_ *consul.Config, _ *config.RuntimeConfig) {
}

// validateFIPSConfig is a noop stub for the func defined in agent_ent.go
func validateFIPSConfig(_ *config.RuntimeConfig) error {
	return nil
}

// WriteEvent is a noop stub for the func defined agent_ent.go
func (a *Agent) WriteEvent(eventType string, payload interface{}) {
}

// startLicenseManager is used to start the license management process
func (a *Agent) startLicenseManager(_ context.Context) error {
	return nil
}

// stopLicenseManager is used to stop the license management go routines
func (a *Agent) stopLicenseManager() {}

// enterpriseStats outputs all the Agent stats specific to Consul Enterprise
func (a *Agent) enterpriseStats() map[string]map[string]string {
	return nil
}

// AgentEnterpriseMeta gives the partition of the agent (ADR-0025 step 6).
func (a *Agent) AgentEnterpriseMeta() *acl.EnterpriseMeta {
	return structs.NodeEnterpriseMetaInPartition(a.config.PartitionOrEmpty())
}

func (a *Agent) registerEntCache() {}

func (*Agent) fillEnterpriseProxyDataSources(*proxycfg.DataSources) {}

func (a *Agent) writeAuditRPCEvent(_ string, _ string) interface{} {
	return nil
}
