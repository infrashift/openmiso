// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// The names of the partitions (ADR-0025).
const (
	// WildcardPartitionName matches all the partitions. A write cannot use
	// it.
	WildcardPartitionName = WildcardName
	// DefaultPartitionName is the name of the default partition. The normal
	// form of this name in an EnterpriseMeta is "".
	DefaultPartitionName = "default"
)

// DefaultNamespaceName is the name of the default namespace. The intention
// code uses the same name.
const DefaultNamespaceName = "default"

// EnterpriseConfig holds the enterprise settings of Config.
type EnterpriseConfig struct {
	// TokenNamespace is the namespace of the token of the authorizer. ""
	// is the namespace default (ADR-0024).
	TokenNamespace string
	// TokenPartition is the partition of the token of the authorizer. ""
	// is the default partition (ADR-0025).
	TokenPartition string
	// Exports reads the exported services of the other partitions. With nil,
	// an export gives no access (ADR-0025).
	Exports ExportFetcher
}

// Close releases the resources of the enterprise settings.
func (*EnterpriseConfig) Close() {
	// do nothing
}
