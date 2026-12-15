// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import "github.com/infrashift/openmiso/acl"

// EnterpriseRuntimeConfig has the partition of the agent (ADR-0025).
type EnterpriseRuntimeConfig struct {
	// Partition is the admin partition of a client agent, in the normal
	// form. "" is the default partition. A server is always in the default
	// partition.
	Partition string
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
