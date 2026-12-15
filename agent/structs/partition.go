// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"strings"
	"time"

	"github.com/infrashift/openmiso/acl"
)

// DefaultPartitionDescription is the description of the default partition.
const DefaultPartitionDescription = "Builtin Default Partition"

// Partition is the definition of an admin partition (ADR-0025).
type Partition struct {
	// Name is the name of the partition. It is a DNS label in lowercase.
	Name string
	// Description is free text. OpenMiso does not use it.
	Description string `json:",omitempty"`
	// DisableGossip stops the LAN gossip pool of the partition. Then no
	// client agent can join the partition.
	DisableGossip bool `json:",omitempty"`
	// DeletedAt is the time of the delete request. The server deletes the
	// data of the partition, and then the partition.
	DeletedAt *time.Time `json:",omitempty" bexpr:"-"`

	RaftIndex `bexpr:"-"`
}

// DefaultPartition gives the definition of the default partition.
func DefaultPartition() *Partition {
	return &Partition{
		Name:        acl.DefaultPartitionName,
		Description: DefaultPartitionDescription,
	}
}

// Normalize makes the name lowercase.
func (p *Partition) Normalize() {
	p.Name = strings.ToLower(p.Name)
}

// Verify gives an error when the definition is not valid. Call Normalize
// first.
func (p *Partition) Verify() error {
	return acl.ValidatePartitionName(p.Name)
}

// IsDeleted reports whether the partition has a delete request.
func (p *Partition) IsDeleted() bool {
	return p.DeletedAt != nil
}

// Clone gives a deep copy of the partition.
func (p *Partition) Clone() *Partition {
	if p == nil {
		return nil
	}
	out := *p
	if p.DeletedAt != nil {
		at := *p.DeletedAt
		out.DeletedAt = &at
	}
	return &out
}

// PartitionUpsertRequest is the raft entry that adds or replaces a
// partition (ADR-0025).
type PartitionUpsertRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Partition is the new definition.
	Partition Partition

	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *PartitionUpsertRequest) RequestDatacenter() string {
	return r.Datacenter
}

// PartitionDeleteRequest is the raft entry that removes the row of a
// partition. The delete routine sends it after it deletes the data of the
// partition (ADR-0025).
type PartitionDeleteRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Name is the name of the partition.
	Name string

	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *PartitionDeleteRequest) RequestDatacenter() string {
	return r.Datacenter
}

// PartitionOp is the operation of a PartitionApplyRequest.
type PartitionOp string

const (
	// PartitionOpUpsert adds or replaces a partition.
	PartitionOpUpsert PartitionOp = "upsert"
	// PartitionOpDelete marks a partition for delete. The leader then
	// deletes its data and the partition (ADR-0025).
	PartitionOpDelete PartitionOp = "delete"
)

// PartitionApplyRequest is the request of the RPC Partition.Apply.
type PartitionApplyRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Op is the operation.
	Op PartitionOp
	// Partition is the definition for an upsert. A delete uses only its
	// name.
	Partition Partition
	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *PartitionApplyRequest) RequestDatacenter() string {
	return r.Datacenter
}

// PartitionReadRequest is the request of the RPC Partition.Read.
type PartitionReadRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Name is the name of the partition.
	Name string
	QueryOptions
}

// RequestDatacenter gives the target datacenter of the request.
func (r *PartitionReadRequest) RequestDatacenter() string {
	return r.Datacenter
}

// PartitionResponse is the response of the RPC Partition.Read.
type PartitionResponse struct {
	Partition *Partition
	QueryMeta
}

// PartitionListResponse is the response of the RPC Partition.List.
type PartitionListResponse struct {
	Partitions []*Partition
	QueryMeta
}
