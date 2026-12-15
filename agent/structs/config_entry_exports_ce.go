// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

func (e *ExportedServicesConfigEntry) validateServicesEnterprise() error {
	for i, svc := range e.Services {
		for j, consumer := range svc.Consumers {
			// TODO(ADR-0025): step 7 accepts a partition consumer.
			if !acl.IsDefaultPartition(consumer.Partition) {
				return fmt.Errorf("Services[%d].Consumers[%d]: partition consumers are not supported yet", i, j)
			}
			if consumer.SamenessGroup != "" {
				return fmt.Errorf("Services[%d].Consumers[%d]: sameness-groups are an enterprise-only feature", i, j)
			}
		}
	}
	return nil
}
