// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import "encoding/json"

// ExportedServicesConfigEntry holds the exported services of one admin
// partition. Only Consul Enterprise has admin partitions.
type ExportedServicesConfigEntry struct {
	// Name is the name of the partition of the ExportedServicesConfigEntry.
	// Only Consul Enterprise has partitions.
	Name string `json:",omitempty"`

	// Partition is the partition that holds the ExportedServicesConfigEntry.
	// If the partition is not the same as the name, the name replaces the
	// partition. Only Consul Enterprise has partitions.
	Partition string `json:",omitempty"`

	// Services is the list of the services to export, each with the list of
	// the partitions that get the service.
	Services []ExportedService `json:",omitempty"`

	// Meta is the metadata of the config entry.
	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. Only
	// the server sets this field.
	CreateIndex uint64

	// ModifyIndex is the index for the check-and-set operations. You can also
	// put it in the WaitIndex of the QueryOptions to make a query that waits
	// for a change.
	ModifyIndex uint64
}

// ExportedService tells how to export a service in the local partition to
// other partitions.
type ExportedService struct {
	// Name is the name of the service to export.
	Name string

	// Namespace is the namespace to export the service from.
	Namespace string `json:",omitempty"`

	// Consumers is the list of the downstream consumers of the service.
	Consumers []ServiceConsumer `json:",omitempty"`
}

// ServiceConsumer is a downstream consumer of an exported service.
// You can set at most one of Partition or Peer.
type ServiceConsumer struct {
	// Partition is the admin partition to export the service to.
	Partition string `json:",omitempty"`

	// Peer is the name of the peer to export the service to.
	Peer string `json:",omitempty" alias:"peer_name"`

	// SamenessGroup is the name of the sameness group to export the service to.
	SamenessGroup string `json:",omitempty" alias:"sameness_group"`
}

// GetKind implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetKind() string { return ExportedServices }

// GetName implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetName() string { return e.Name }

// GetPartition implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetPartition() string { return e.Name }

// GetNamespace implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetNamespace() string { return "" }

// GetMeta implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *ExportedServicesConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// MarshalJSON adds the Kind field, so that a decoder can decode the JSON into
// the correct type.
// MarshalJSON implements ConfigEntry.
func (e *ExportedServicesConfigEntry) MarshalJSON() ([]byte, error) {
	type Alias ExportedServicesConfigEntry
	source := &struct {
		Kind string
		*Alias
	}{
		Kind:  ExportedServices,
		Alias: (*Alias)(e),
	}
	return json.Marshal(source)
}
