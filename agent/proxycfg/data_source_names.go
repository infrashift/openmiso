// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"

	"github.com/infrashift/openmiso/agent/structs"
)

// notifier is the interface of a data source for one type of request.
type notifier[R any] interface {
	Notify(ctx context.Context, req R, correlationID string, ch chan<- UpdateEvent) error
}

// namedSource is a data source that gives each request the names of its
// partition and its namespace. See DataSources.WithNames.
type namedSource[R any] struct {
	next  notifier[R]
	names func(R) R // semscope: allow(NASA-P10-09) the request types have no common method.
}

// The next data source gets a copy of req with the names.
func (s namedSource[R]) Notify(ctx context.Context, req R, correlationID string, ch chan<- UpdateEvent) error {
	return s.next.Notify(ctx, s.names(req), correlationID, ch)
}

// WithNames gives data sources that add the name "default" to the requests.
//
// A proxy knows the partition and the namespace of each request. But the
// normal form of "default" is the empty value, and a server gives an empty
// value the value of the token. Without the name, a proxy in the partition p1
// gets the service of p1 in place of the service of default (ADR-0025).
//
// The other data sources have requests with the names, or requests without a
// partition.
func (d DataSources) WithNames() DataSources { //nolint:gocritic // hugeParam: the function changes a copy.
	d.ConfigEntry = namedSource[*structs.ConfigEntryQuery]{d.ConfigEntry, configEntryNames}
	d.ConfigEntryList = namedSource[*structs.ConfigEntryQuery]{d.ConfigEntryList, configEntryNames}
	d.ExportedPeeredServices = namedSource[*structs.DCSpecificRequest]{d.ExportedPeeredServices, datacenterNames}
	d.FederationStateListMeshGateways = namedSource[*structs.DCSpecificRequest]{d.FederationStateListMeshGateways, datacenterNames}
	d.GatewayServices = namedSource[*structs.ServiceSpecificRequest]{d.GatewayServices, serviceNames}
	d.Health = namedSource[*structs.ServiceSpecificRequest]{d.Health, serviceNames}
	d.Intentions = namedSource[*structs.ServiceSpecificRequest]{d.Intentions, serviceNames}
	d.IntentionUpstreams = namedSource[*structs.ServiceSpecificRequest]{d.IntentionUpstreams, serviceNames}
	d.IntentionUpstreamsDestination = namedSource[*structs.ServiceSpecificRequest]{d.IntentionUpstreamsDestination, serviceNames}
	d.InternalServiceDump = namedSource[*structs.ServiceDumpRequest]{d.InternalServiceDump, serviceDumpNames}
	d.PeeredUpstreams = namedSource[*structs.PartitionSpecificRequest]{d.PeeredUpstreams, partitionNames}
	d.ResolvedServiceConfig = namedSource[*structs.ServiceConfigRequest]{d.ResolvedServiceConfig, serviceConfigNames}
	d.ServiceGateways = namedSource[*structs.ServiceSpecificRequest]{d.ServiceGateways, serviceNames}
	d.ServiceList = namedSource[*structs.DCSpecificRequest]{d.ServiceList, datacenterNames}
	return d
}

func configEntryNames(req *structs.ConfigEntryQuery) *structs.ConfigEntryQuery {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}

func datacenterNames(req *structs.DCSpecificRequest) *structs.DCSpecificRequest {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}

func partitionNames(req *structs.PartitionSpecificRequest) *structs.PartitionSpecificRequest {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}

func serviceConfigNames(req *structs.ServiceConfigRequest) *structs.ServiceConfigRequest {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}

func serviceDumpNames(req *structs.ServiceDumpRequest) *structs.ServiceDumpRequest {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}

func serviceNames(req *structs.ServiceSpecificRequest) *structs.ServiceSpecificRequest {
	named := *req
	named.EnterpriseMeta = req.WithNames()
	return &named
}
