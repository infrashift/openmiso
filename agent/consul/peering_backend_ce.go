// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"github.com/infrashift/openmiso/acl"
)

// enterpriseCheckPartitions gives an error when partition is not the
// wildcard and not a valid name. An empty partition is the partition of the
// token. The ACL resolver refuses a partition that does not exist
// (ADR-0025).
func (b *PeeringBackend) enterpriseCheckPartitions(partition string) error {
	if partition == acl.WildcardPartitionName {
		return nil
	}
	return acl.ValidatePartitionName(acl.PartitionOrDefault(partition))
}

// enterpriseCheckNamespaces gives an error when namespace is not a valid
// namespace name. An empty namespace is the default namespace (ADR-0024).
func (b *PeeringBackend) enterpriseCheckNamespaces(namespace string) error {
	if namespace == "" {
		return nil
	}
	return acl.ValidateNamespaceName(acl.NamespaceOrDefault(acl.NormalizeNamespace(namespace)))
}
