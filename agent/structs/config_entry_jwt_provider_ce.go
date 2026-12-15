// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

func (e *JWTProviderConfigEntry) validatePartitionAndNamespace() error {
	if !acl.IsDefaultPartition(e.PartitionOrDefault()) {
		return fmt.Errorf("Partitions are an enterprise only feature")
	}

	if err := requireDefaultNamespace(JWTProvider, &e.EnterpriseMeta); err != nil {
		return err
	}

	return nil
}
