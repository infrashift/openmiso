// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

// ResourceDescriptor is the name of a resource in a PermissionDeniedError.
// TODO(ADR-0013): Phase 7 adds the namespace and the partition.
type ResourceDescriptor struct {
	Name string
}

// NewResourceDescriptor gives the descriptor of a named resource.
func NewResourceDescriptor(name string, _ *AuthorizerContext) ResourceDescriptor {
	return ResourceDescriptor{Name: name}
}

// ToString gives the name in double quotes.
func (od *ResourceDescriptor) ToString() string {
	return "\"" + od.Name + "\""
}
