// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the destination partition and namespace of the
// upstream. An empty value gives the default value here. Use DestinationIDIn
// to apply the values of the local service (ADR-0024, ADR-0025).
func (us *Upstream) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(us.DestinationPartition, us.DestinationNamespace)
	return &entMeta
}

// DestinationID gives the name of the destination with its partition and its
// namespace.
func (us *Upstream) DestinationID() PeeredServiceName {
	return PeeredServiceName{
		Peer:        us.DestinationPeer,
		ServiceName: NewServiceName(us.DestinationName, us.GetEnterpriseMeta()),
	}
}

// DestinationIDIn gives DestinationID. For an upstream with no peer, an
// empty DestinationNamespace gives the namespace of local, the meta of the
// local service (ADR-0024). An empty DestinationPartition gives the
// partition of local (ADR-0025). An explicit "default" stays "default".
func (us *Upstream) DestinationIDIn(local *acl.EnterpriseMeta) PeeredServiceName {
	psn := us.DestinationID()
	if us.DestinationPeer != "" || local == nil {
		return psn
	}
	// An empty namespace or partition is the one of the local service
	// (ADR-0024, ADR-0025).
	ns := us.DestinationNamespace
	if ns == "" {
		ns = local.NamespaceOrEmpty()
	}
	partition := us.DestinationPartition
	if partition == "" {
		partition = local.PartitionOrEmpty()
	}
	psn.ServiceName.EnterpriseMeta = acl.NewEnterpriseMetaWithPartition(partition, ns)
	return psn
}

// enterpriseStringPrefix gives "<partition>/" for an explicit partition
// other than default, then "<namespace>/" for an explicit namespace other
// than default. Use it only for logs.
func (us *Upstream) enterpriseStringPrefix() string {
	prefix := ""
	if partition := acl.NormalizePartition(us.DestinationPartition); partition != "" {
		prefix = partition + "/"
	}
	if ns := acl.NormalizeNamespace(us.DestinationNamespace); ns != "" {
		prefix += ns + "/"
	}
	return prefix
}
