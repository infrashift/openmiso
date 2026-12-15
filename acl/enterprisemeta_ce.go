// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"hash"
	"strings"
)

// EnterpriseMeta holds the namespace and the partition of an object.
// ADR-0024 adds the namespace. Each object is in the default partition.
type EnterpriseMeta struct {
	// Namespace is the name of the namespace of the object. An empty value
	// is the default namespace.
	Namespace string `json:",omitempty" codec:",omitempty"`
}

// ToEnterprisePolicyMeta gives the enterprise data of a policy in the same
// namespace.
func (m *EnterpriseMeta) ToEnterprisePolicyMeta() *EnterprisePolicyMeta {
	return &EnterprisePolicyMeta{Namespace: m.NamespaceOrEmpty()}
}

// DefaultEnterpriseMeta gives the default namespace of the default
// partition.
func DefaultEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{}
}

// WildcardEnterpriseMeta gives the data that matches all namespaces and
// all partitions.
func WildcardEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{Namespace: WildcardName}
}

// EstimateSize gives the size of the data in bytes.
func (m *EnterpriseMeta) EstimateSize() int {
	return len(m.namespace())
}

// namespace gives the namespace as it is. A nil m gives "". The CE code
// calls the methods of a nil *EnterpriseMeta, so each method allows nil.
func (m *EnterpriseMeta) namespace() string {
	if m == nil {
		return ""
	}
	return m.Namespace
}

// AddToHash adds the namespace to a hash. It adds nothing for the default
// namespace, so the hash of an object in the default namespace does not
// change.
func (m *EnterpriseMeta) AddToHash(h hash.Hash, _ bool) {
	if m.NamespaceOrEmpty() == "" {
		return
	}
	h.Write([]byte(m.namespace()))
}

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
	return NamespaceOrDefault(m.namespace())
}

// EqualNamespaces reports whether two namespace names refer to the same
// namespace.
func EqualNamespaces(a, b string) bool {
	return NormalizeNamespace(a) == NormalizeNamespace(b)
}

// NamespaceOrDefault gives the namespace, or DefaultNamespaceName when it is
// empty.
func NamespaceOrDefault(ns string) string {
	if ns == "" {
		return DefaultNamespaceName
	}
	return ns
}

// NamespaceOrEmpty gives the namespace, or "" for the default namespace.
func (m *EnterpriseMeta) NamespaceOrEmpty() string {
	return NormalizeNamespace(m.namespace())
}

// InDefaultNamespace reports whether the object is in the default
// namespace.
func (m *EnterpriseMeta) InDefaultNamespace() bool {
	return m.NamespaceOrEmpty() == ""
}

// Merge copies the namespace and the partition of other where m has none.
func (m *EnterpriseMeta) Merge(other *EnterpriseMeta) {
	if m == nil || other == nil || m.Namespace != "" {
		return
	}
	m.Namespace = other.Namespace
}

// MergeNoWildcard is Merge, but it does not copy a wildcard value.
func (m *EnterpriseMeta) MergeNoWildcard(other *EnterpriseMeta) {
	if other == nil || other.Namespace == WildcardName {
		return
	}
	m.Merge(other)
}

// Normalize gives the namespace and the partition their normal form.
func (m *EnterpriseMeta) Normalize() {
	m.NormalizeNamespace()
}

// NormalizePartition sets an empty partition to the default partition.
func (*EnterpriseMeta) NormalizePartition() {}

// NormalizeNamespace gives the namespace its normal form. See the function
// NormalizeNamespace.
func (m *EnterpriseMeta) NormalizeNamespace() {
	if m == nil {
		return
	}
	m.Namespace = NormalizeNamespace(m.Namespace)
}

// Matches reports whether m matches other. A wildcard matches all values.
func (m *EnterpriseMeta) Matches(other *EnterpriseMeta) bool {
	if m.namespace() == WildcardName || other.namespace() == WildcardName {
		return true
	}
	return m.IsSame(other)
}

// IsSame reports whether m and other have the same namespace and the same
// partition.
func (m *EnterpriseMeta) IsSame(other *EnterpriseMeta) bool {
	return EqualNamespaces(m.namespace(), other.namespace())
}

// LessThan reports whether m sorts before other.
func (m *EnterpriseMeta) LessThan(other *EnterpriseMeta) bool {
	return m.NamespaceOrEmpty() < other.NamespaceOrEmpty()
}

// WithWildcardNamespace gives a copy of m with the wildcard namespace.
func (*EnterpriseMeta) WithWildcardNamespace() *EnterpriseMeta {
	return &EnterpriseMeta{Namespace: WildcardName}
}

// UnsetPartition removes the partition.
func (m *EnterpriseMeta) UnsetPartition() {}

// OverridePartition sets the partition.
func (m *EnterpriseMeta) OverridePartition(_ string) {}

// NewEnterpriseMetaWithPartition gives the data for a partition and a
// namespace. OpenMiso has only the default partition. The namespace gets its
// normal form.
func NewEnterpriseMetaWithPartition(_, namespace string) EnterpriseMeta {
	return EnterpriseMeta{Namespace: NormalizeNamespace(namespace)}
}

// FillAuthzContext copies the namespace into the authorizer context.
// OpenMiso has only the default partition.
func (m *EnterpriseMeta) FillAuthzContext(ctx *AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Namespace = m.NamespaceOrEmpty()
}

// NormalizeNamespace gives the normal form of a namespace name. The name
// becomes lowercase, and the default namespace becomes "".
func NormalizeNamespace(ns string) string {
	ns = strings.ToLower(ns)
	if ns == DefaultNamespaceName {
		return ""
	}
	return ns
}
