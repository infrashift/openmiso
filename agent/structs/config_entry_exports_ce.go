// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// validateServicesEnterprise checks the partition and the sameness group of
// each consumer. A partition cannot export a service to itself (ADR-0025).
func (e *ExportedServicesConfigEntry) validateServicesEnterprise() error {
	for i, svc := range e.Services {
		for j, consumer := range svc.Consumers {
			if err := e.validateConsumerPartition(consumer.Partition); err != nil {
				return fmt.Errorf("Services[%d].Consumers[%d]: %w", i, j, err)
			}
			if consumer.SamenessGroup != "" {
				return fmt.Errorf("Services[%d].Consumers[%d]: sameness-groups are an enterprise-only feature", i, j)
			}
		}
	}
	return nil
}

// validateConsumerPartition gives an error when partition is not empty and
// cannot be a consumer of the entry.
func (e *ExportedServicesConfigEntry) validateConsumerPartition(partition string) error {
	if partition == "" {
		return nil
	}
	if err := acl.ValidatePartitionName(acl.PartitionOrDefault(partition)); err != nil {
		return err
	}
	if acl.EqualPartitions(partition, e.Name) {
		return fmt.Errorf("a partition cannot export a service to itself")
	}
	return nil
}
