// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
)

func (b *PeeringBackend) enterpriseCheckPartitions(partition string) error {
	if partition == "" || strings.EqualFold(partition, "default") {
		return nil
	}
	return fmt.Errorf("partitions are not supported yet")
}

// enterpriseCheckNamespaces gives an error when namespace is not a valid
// namespace name. An empty namespace is the default namespace (ADR-0024).
func (b *PeeringBackend) enterpriseCheckNamespaces(namespace string) error {
	if namespace == "" {
		return nil
	}
	return acl.ValidateNamespaceName(acl.NamespaceOrDefault(acl.NormalizeNamespace(namespace)))
}
