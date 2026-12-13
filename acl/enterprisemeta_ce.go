// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import "hash"

// EnterpriseMeta holds the namespace and the partition of an object.
// TODO(ADR-0013): Phase 7 adds the fields. Until then, each object is in
// the default namespace of the default partition.
type EnterpriseMeta struct{}

// ToEnterprisePolicyMeta gives the enterprise data of a policy in the same
// namespace. It gives nil.
func (m *EnterpriseMeta) ToEnterprisePolicyMeta() *EnterprisePolicyMeta {
	return nil
}

// DefaultEnterpriseMeta gives the default namespace of the default
// partition.
func DefaultEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{}
}

// WildcardEnterpriseMeta gives the data that matches all namespaces and
// all partitions.
func WildcardEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{}
}

// EstimateSize gives the size of the data in bytes. It gives 0.
func (m *EnterpriseMeta) EstimateSize() int {
	return 0
}

// AddToHash adds the data to a hash. It adds nothing.
func (m *EnterpriseMeta) AddToHash(_ hash.Hash, _ bool) {}

// PartitionOrDefault gives the partition, or "default" when it is empty.
func (m *EnterpriseMeta) PartitionOrDefault() string {
	return "default"
}

// EqualPartitions reports whether two partition names refer to the same
// partition.
func EqualPartitions(_, _ string) bool {
	return true
}

// IsDefaultPartition reports whether the name refers to the default
// partition.
func IsDefaultPartition(_ string) bool {
	return true
}

// PartitionOrDefault gives the partition, or "default" when it is empty.
func PartitionOrDefault(_ string) string {
	return "default"
}

// PartitionOrEmpty gives the partition, or "" for the default partition.
func (m *EnterpriseMeta) PartitionOrEmpty() string {
	return ""
}

// InDefaultPartition reports whether the object is in the default
// partition.
func (m *EnterpriseMeta) InDefaultPartition() bool {
	return true
}

// NamespaceOrDefault gives the namespace, or DefaultNamespaceName when it is
// empty.
func (m *EnterpriseMeta) NamespaceOrDefault() string {
	return DefaultNamespaceName
}

// EqualNamespaces reports whether two namespace names refer to the same
// namespace.
func EqualNamespaces(_, _ string) bool {
	return true
}

// NamespaceOrDefault gives the namespace, or DefaultNamespaceName when it is
// empty.
func NamespaceOrDefault(_ string) string {
	return DefaultNamespaceName
}

// NamespaceOrEmpty gives the namespace, or "" for the default namespace.
func (m *EnterpriseMeta) NamespaceOrEmpty() string {
	return ""
}

// InDefaultNamespace reports whether the object is in the default
// namespace.
func (m *EnterpriseMeta) InDefaultNamespace() bool {
	return true
}

// Merge copies the namespace and the partition of other where m has none.
func (m *EnterpriseMeta) Merge(_ *EnterpriseMeta) {}

// MergeNoWildcard is Merge, but it does not copy a wildcard value.
func (m *EnterpriseMeta) MergeNoWildcard(_ *EnterpriseMeta) {}

// Normalize sets the empty namespace and partition to their defaults.
func (*EnterpriseMeta) Normalize() {}

// NormalizePartition sets an empty partition to the default partition.
func (*EnterpriseMeta) NormalizePartition() {}

// NormalizeNamespace sets an empty namespace to the default namespace.
func (*EnterpriseMeta) NormalizeNamespace() {}

// Matches reports whether m matches other. A wildcard matches all values.
func (m *EnterpriseMeta) Matches(_ *EnterpriseMeta) bool {
	return true
}

// IsSame reports whether m and other have the same namespace and the same
// partition.
func (m *EnterpriseMeta) IsSame(_ *EnterpriseMeta) bool {
	return true
}

// LessThan reports whether m sorts before other.
func (m *EnterpriseMeta) LessThan(_ *EnterpriseMeta) bool {
	return false
}

// WithWildcardNamespace gives a copy of m with the wildcard namespace.
func (m *EnterpriseMeta) WithWildcardNamespace() *EnterpriseMeta {
	return &EnterpriseMeta{}
}

// UnsetPartition removes the partition.
func (m *EnterpriseMeta) UnsetPartition() {}

// OverridePartition sets the partition.
func (m *EnterpriseMeta) OverridePartition(_ string) {}

// NewEnterpriseMetaWithPartition gives the data for a partition and a
// namespace.
func NewEnterpriseMetaWithPartition(_, _ string) EnterpriseMeta {
	return EnterpriseMeta{}
}

// FillAuthzContext copies the namespace and the partition into the
// authorizer context.
func (*EnterpriseMeta) FillAuthzContext(_ *AuthorizerContext) {}

// NormalizeNamespace gives the normal form of a namespace name.
func NormalizeNamespace(_ string) string {
	return ""
}
