// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"strings"
)

func (b *PeeringBackend) enterpriseCheckPartitions(partition string) error {
	if partition == "" || strings.EqualFold(partition, "default") {
		return nil
	}
	return fmt.Errorf("partitions are not supported yet")
}

func (b *PeeringBackend) enterpriseCheckNamespaces(namespace string) error {
	if namespace == "" || strings.EqualFold(namespace, "default") {
		return nil
	}
	return fmt.Errorf("namespaces are not supported yet")
}
