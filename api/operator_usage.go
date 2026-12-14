// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// Usage is the usage data of each datacenter.
type Usage struct {
	// Usage is a map of the datacenter to its usage data.
	Usage map[string]ServiceUsage
}

// ServiceUsage contains the numbers of services and service instances of a
// datacenter.
type ServiceUsage struct {
	Nodes                   int
	Services                int
	ServiceInstances        int
	ConnectServiceInstances map[string]int
	// BillableServiceInstances counts the instances of the typical service
	// kind (not Connect, or Connect native). It does not count the "consul"
	// service.
	BillableServiceInstances int
	// PartitionNamespaceServices is a map of the partition and the namespace
	// to the number of unique services in the namespace.
	PartitionNamespaceServices map[string]map[string]int
	// PartitionNamespaceServiceInstances is a map of the partition and the
	// namespace to the number of service instances in the namespace.
	PartitionNamespaceServiceInstances map[string]map[string]int
	// PartitionNamespaceConnectServiceInstances is a map of the partition,
	// the namespace and the kind to the number of service mesh instances in
	// the namespace.
	PartitionNamespaceConnectServiceInstances map[string]map[string]map[string]int
	// PartitionNamespaceBillableServiceInstances is a map of the partition
	// and the namespace to the number of billable instances in the namespace.
	PartitionNamespaceBillableServiceInstances map[string]map[string]int
}

// Usage returns the usage data of the datacenter.
func (op *Operator) Usage(q *QueryOptions) (*Usage, *QueryMeta, error) {
	return queryValue[*Usage](q.Context(), op.c, "/v1/operator/usage", nil, q)
}
