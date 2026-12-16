// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/audit"
)

// EnterpriseRuntimeConfig has the partition (ADR-0025) and the audit log
// (ADR-0026) of the agent.
type EnterpriseRuntimeConfig struct {
	// Partition is the admin partition of a client agent, in the normal
	// form. "" is the default partition. A server is always in the default
	// partition.
	Partition string

	// AuditSinks has the files of the audit log, in the order of their names.
	// It is empty when the audit log is off. A reload does not change it.
	AuditSinks []audit.SinkConfig
}

// PartitionOrEmpty gives the partition of the agent. "" is the default
// partition.
func (c *RuntimeConfig) PartitionOrEmpty() string {
	return acl.NormalizePartition(c.Partition)
}

// PartitionOrDefault gives the same value as PartitionOrEmpty. The callers
// give the value to acl functions, which accept the two forms of the
// default partition.
func (c *RuntimeConfig) PartitionOrDefault() string {
	return acl.NormalizePartition(c.Partition)
}
