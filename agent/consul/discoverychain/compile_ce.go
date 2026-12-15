// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discoverychain

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// GetEnterpriseMeta gives the namespace where the compiler compiles the
// chain (ADR-0024).
func (c *compiler) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := structs.NewEnterpriseMetaInDefaultPartition(c.evaluateInNamespace)
	return &entMeta
}
