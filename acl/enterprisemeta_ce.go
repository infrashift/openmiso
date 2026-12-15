// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"hash"
	"strings"
)

// EnterpriseMeta holds the namespace and the partition of an object.
// ADR-0024 adds the namespace, and ADR-0025 adds the partition.
type EnterpriseMeta struct {
	// Partition is the name of the partition of the object. An empty value
	// is the default partition.
	Partition string `json:",omitempty" codec:",omitempty"`
	// Namespace is the name of the namespace of the object. An empty value
	// is the default namespace.
	Namespace string `json:",omitempty" codec:",omitempty"`
}

// ToEnterprisePolicyMeta gives the enterprise data of a policy in the same
// partition and namespace.
func (m *EnterpriseMeta) ToEnterprisePolicyMeta() *EnterprisePolicyMeta {
	return &EnterprisePolicyMeta{Namespace: m.NamespaceOrEmpty(), Partition: m.PartitionOrEmpty()}
}

// DefaultEnterpriseMeta gives the default namespace of the default
// partition.
func DefaultEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{}
}

// WildcardEnterpriseMeta gives the data that matches all namespaces and
// all partitions.
func WildcardEnterpriseMeta() *EnterpriseMeta {
	return &EnterpriseMeta{Partition: WildcardPartitionName, Namespace: WildcardName}
}

// EstimateSize gives the size of the data in bytes.
func (m *EnterpriseMeta) EstimateSize() int {
	return len(m.partition()) + len(m.namespace())
}

// namespace gives the namespace as it is. A nil m gives "". The CE code
// calls the methods of a nil *EnterpriseMeta, so each method allows nil.
func (m *EnterpriseMeta) namespace() string {
	if m == nil {
		return ""
	}
	return m.Namespace
}

// partition gives the partition as it is. A nil m gives "".
func (m *EnterpriseMeta) partition() string {
	if m == nil {
		return ""
	}
	return m.Partition
}

// AddToHash adds the partition and the namespace to a hash. It adds nothing
// for a default value, so the hash of an object in the default namespace of
// the default partition does not change.
func (m *EnterpriseMeta) AddToHash(h hash.Hash, _ bool) {
	if p := m.PartitionOrEmpty(); p != "" {
		h.Write([]byte(p + "/"))
	}
	if m.NamespaceOrEmpty() == "" {
		return
	}
	h.Write([]byte(m.namespace()))
}

// PartitionOrDefault gives the partition, or DefaultPartitionName when it is
// empty.
func (m *EnterpriseMeta) PartitionOrDefault() string {
	return PartitionOrDefault(m.partition())
}

// EqualPartitions reports whether two partition names refer to the same
// partition.
func EqualPartitions(a, b string) bool {
	return NormalizePartition(a) == NormalizePartition(b)
}

// IsDefaultPartition reports whether the name refers to the default
// partition.
func IsDefaultPartition(name string) bool {
	return NormalizePartition(name) == ""
}

// PartitionOrDefault gives the partition, or DefaultPartitionName when it is
// empty.
func PartitionOrDefault(name string) string {
	if p := NormalizePartition(name); p != "" {
		return p
	}
	return DefaultPartitionName
}

// PartitionOrEmpty gives the partition, or "" for the default partition.
func (m *EnterpriseMeta) PartitionOrEmpty() string {
	return NormalizePartition(m.partition())
}

// InDefaultPartition reports whether the object is in the default
// partition.
func (m *EnterpriseMeta) InDefaultPartition() bool {
	return m.PartitionOrEmpty() == ""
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

// Merge copies the partition and the namespace of other where m has none.
func (m *EnterpriseMeta) Merge(other *EnterpriseMeta) {
	if m == nil || other == nil {
		return
	}
	if m.Partition == "" {
		m.Partition = other.Partition
	}
	if m.Namespace == "" {
		m.Namespace = other.Namespace
	}
}

// MergeNoWildcard is Merge, but it does not copy a wildcard value.
func (m *EnterpriseMeta) MergeNoWildcard(other *EnterpriseMeta) {
	if m == nil || other == nil {
		return
	}
	if m.Partition == "" && other.Partition != WildcardPartitionName {
		m.Partition = other.Partition
	}
	if m.Namespace == "" && other.Namespace != WildcardName {
		m.Namespace = other.Namespace
	}
}

// Normalize gives the namespace and the partition their normal form.
func (m *EnterpriseMeta) Normalize() {
	m.NormalizePartition()
	m.NormalizeNamespace()
}

// NormalizePartition gives the partition its normal form. See the function
// NormalizePartition.
func (m *EnterpriseMeta) NormalizePartition() {
	if m == nil {
		return
	}
	m.Partition = NormalizePartition(m.Partition)
}

// NormalizeNamespace gives the namespace its normal form. See the function
// NormalizeNamespace.
func (m *EnterpriseMeta) NormalizeNamespace() {
	if m == nil {
		return
	}
	m.Namespace = NormalizeNamespace(m.Namespace)
}

// Matches reports whether m matches other. A wildcard matches all values of
// its field.
func (m *EnterpriseMeta) Matches(other *EnterpriseMeta) bool {
	partitionMatch := m.partition() == WildcardPartitionName || other.partition() == WildcardPartitionName ||
		EqualPartitions(m.partition(), other.partition())
	namespaceMatch := m.namespace() == WildcardName || other.namespace() == WildcardName ||
		EqualNamespaces(m.namespace(), other.namespace())
	return partitionMatch && namespaceMatch
}

// IsSame reports whether m and other have the same namespace and the same
// partition.
func (m *EnterpriseMeta) IsSame(other *EnterpriseMeta) bool {
	return EqualPartitions(m.partition(), other.partition()) &&
		EqualNamespaces(m.namespace(), other.namespace())
}

// LessThan reports whether m sorts before other. The partition sorts first.
func (m *EnterpriseMeta) LessThan(other *EnterpriseMeta) bool {
	if a, b := m.PartitionOrEmpty(), other.PartitionOrEmpty(); a != b {
		return a < b
	}
	return m.NamespaceOrEmpty() < other.NamespaceOrEmpty()
}

// WithWildcardNamespace gives a copy of m with the wildcard namespace. The
// copy keeps the partition of m.
func (m *EnterpriseMeta) WithWildcardNamespace() *EnterpriseMeta {
	return &EnterpriseMeta{Partition: m.partition(), Namespace: WildcardName}
}

// UnsetPartition removes the partition.
func (m *EnterpriseMeta) UnsetPartition() {
	if m == nil {
		return
	}
	m.Partition = ""
}

// OverridePartition sets the partition. The partition gets its normal form.
func (m *EnterpriseMeta) OverridePartition(partition string) {
	if m == nil {
		return
	}
	m.Partition = NormalizePartition(partition)
}

// NewEnterpriseMetaWithPartition gives the data for a partition and a
// namespace. Each name gets its normal form.
func NewEnterpriseMetaWithPartition(partition, namespace string) EnterpriseMeta {
	return EnterpriseMeta{Partition: NormalizePartition(partition), Namespace: NormalizeNamespace(namespace)}
}

// RequestEnterpriseMeta gives the data of a request, for the function
// ResolveTokenAndDefaultMeta. An empty value is the value of the token. So
// "default" keeps its name here, and does not get the normal form (ADR-0025).
func RequestEnterpriseMeta(partition, namespace string) *EnterpriseMeta {
	return &EnterpriseMeta{Partition: strings.ToLower(partition), Namespace: strings.ToLower(namespace)}
}

// WithNames gives a copy of m with the name "default" for each default
// value. Use it for a request when m is the correct partition and namespace.
// A server gives an empty value the value of the token, so a request with an
// empty value can go to another partition (ADR-0025).
func (m *EnterpriseMeta) WithNames() EnterpriseMeta {
	return EnterpriseMeta{Partition: m.PartitionOrDefault(), Namespace: m.NamespaceOrDefault()}
}

// CheckPeerNamespace gives the namespace of m its normal form. Then it gives
// ErrInvalidNamespaceName when the name is not valid. The namespace is a name
// of the peer, so it does not need to exist in the local cluster (ADR-0025).
// The wildcard is valid in a query.
func CheckPeerNamespace(m *EnterpriseMeta) error {
	m.NormalizeNamespace()
	if m.Namespace == "" || m.Namespace == WildcardName {
		return nil
	}
	return ValidateNamespaceName(m.Namespace)
}

// FillAuthzContext copies the partition and the namespace into the
// authorizer context.
func (m *EnterpriseMeta) FillAuthzContext(ctx *AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Partition = m.PartitionOrEmpty()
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

// NormalizePartition gives the normal form of a partition name. The name
// becomes lowercase, and the default partition becomes "".
func NormalizePartition(partition string) string {
	partition = strings.ToLower(partition)
	if partition == DefaultPartitionName {
		return ""
	}
	return partition
}
