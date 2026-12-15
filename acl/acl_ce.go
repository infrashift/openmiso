// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// The names of the partitions. TODO(ADR-0013): Phase 7 adds partitions.
const (
	// WildcardPartitionName matches all the partitions.
	WildcardPartitionName = ""
	// DefaultPartitionName is the name of the default partition.
	DefaultPartitionName = ""
)

// DefaultNamespaceName is the name of the default namespace. The intention
// code uses the same name.
const DefaultNamespaceName = "default"

// EnterpriseConfig holds the enterprise settings of Config.
type EnterpriseConfig struct {
	// TokenNamespace is the namespace of the token of the authorizer. ""
	// is the namespace default (ADR-0024).
	TokenNamespace string
}

// Close releases the resources of the enterprise settings.
func (*EnterpriseConfig) Close() {
	// do nothing
}
