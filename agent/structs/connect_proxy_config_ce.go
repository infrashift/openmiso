// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
)

// GetEnterpriseMeta gives the destination namespace of the upstream. An
// empty DestinationNamespace gives the default namespace here. Use
// DestinationIDIn to apply the namespace of the local service (ADR-0024).
func (us *Upstream) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := NewEnterpriseMetaInDefaultPartition(us.DestinationNamespace)
	return &entMeta
}

// DestinationID gives the name of the destination with its namespace.
func (us *Upstream) DestinationID() PeeredServiceName {
	return PeeredServiceName{
		Peer:        us.DestinationPeer,
		ServiceName: NewServiceName(us.DestinationName, us.GetEnterpriseMeta()),
	}
}

// DestinationIDIn gives DestinationID. When the upstream has no
// DestinationNamespace and no peer, the destination is in the namespace of
// local, the meta of the local service (ADR-0024). An explicit "default"
// stays "default".
func (us *Upstream) DestinationIDIn(local *acl.EnterpriseMeta) PeeredServiceName {
	psn := us.DestinationID()
	if us.DestinationNamespace == "" && us.DestinationPeer == "" && local != nil {
		psn.ServiceName.EnterpriseMeta = NewEnterpriseMetaInDefaultPartition(local.NamespaceOrEmpty())
	}
	return psn
}

// enterpriseStringPrefix gives "<namespace>/" for an explicit namespace
// other than default. Use it only for logs.
func (us *Upstream) enterpriseStringPrefix() string {
	if ns := acl.NormalizeNamespace(us.DestinationNamespace); ns != "" {
		return ns + "/"
	}
	return ""
}
