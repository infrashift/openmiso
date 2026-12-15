// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// enterpriseCheckPartitions gives an error when partition is not the
// default partition or the wildcard. TODO(ADR-0025): step 4 accepts each
// partition that exists.
func (b *PeeringBackend) enterpriseCheckPartitions(partition string) error {
	if acl.IsDefaultPartition(partition) || partition == acl.WildcardPartitionName {
		return nil
	}
	return fmt.Errorf("%w: %q", acl.ErrPartitionNotFound, partition)
}

// enterpriseCheckNamespaces gives an error when namespace is not a valid
// namespace name. An empty namespace is the default namespace (ADR-0024).
func (b *PeeringBackend) enterpriseCheckNamespaces(namespace string) error {
	if namespace == "" {
		return nil
	}
	return acl.ValidateNamespaceName(acl.NamespaceOrDefault(acl.NormalizeNamespace(namespace)))
}
