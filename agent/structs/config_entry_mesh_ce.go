// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

// validateEnterpriseMeta refuses a namespace other than default.
func (e *MeshConfigEntry) validateEnterpriseMeta() error {
	return requireDefaultNamespace(MeshConfig, &e.EnterpriseMeta)
}
