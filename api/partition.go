// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Partition is the configuration of one admin partition (ADR-0025).
type Partition struct {
	// Name is the name of the partition.
	Name string `json:"Name"`

	// Description is information about the partition for the user. Consul
	// does not use it.
	Description string `json:"Description,omitempty"`

	// DisableGossip stops the LAN gossip pool of the partition on the
	// servers. Then no client agent can join the partition.
	DisableGossip bool `json:"DisableGossip,omitempty" alias:"disable_gossip"`

	// DeletedAt is the time when the server marked the partition for delete.
	// It can be nil, so that the JSON encoder can omit it.
	DeletedAt *time.Time `json:"DeletedAt,omitempty" alias:"deleted_at"`

	// CreateIndex is the Raft index of the create of the partition.
	CreateIndex uint64 `json:"CreateIndex,omitempty"`

	// ModifyIndex is the Raft index of the last change of the partition.
	ModifyIndex uint64 `json:"ModifyIndex,omitempty"`
}

// UnmarshalJSON also accepts the snake case names of the fields.
func (p *Partition) UnmarshalJSON(data []byte) error {
	type Alias Partition
	aux := struct {
		DisableGossipSnake *bool      `json:"disable_gossip"`
		DeletedAtSnake     *time.Time `json:"deleted_at"`
		*Alias
	}{
		Alias: (*Alias)(p),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.DisableGossipSnake != nil {
		p.DisableGossip = *aux.DisableGossipSnake
	}
	if p.DeletedAt == nil {
		p.DeletedAt = aux.DeletedAtSnake
	}
	return nil
}

// PartitionDefaultName is the name of the default partition.
const PartitionDefaultName = "default"

// Partitions gives access to the partition endpoints.
type Partitions struct {
	c *Client
}

// Partitions returns a handle to the partition endpoints.
func (c *Client) Partitions() *Partitions {
	return &Partitions{c}
}

// Create makes the partition partition.
func (p *Partitions) Create(ctx context.Context, partition *Partition, q *WriteOptions) (*Partition, *WriteMeta, error) {
	if partition.Name == "" {
		return nil, nil, errors.New("must specify a Name for Partition creation")
	}
	return sendPointer[Partition](ctx, p.c, http.MethodPut, "/v1/partition", partition, q)
}

// Update changes the partition partition.
func (p *Partitions) Update(ctx context.Context, partition *Partition, q *WriteOptions) (*Partition, *WriteMeta, error) {
	if partition.Name == "" {
		return nil, nil, errors.New("must specify a Name for Partition updating")
	}
	return sendPointer[Partition](ctx, p.c, http.MethodPut, "/v1/partition/"+partition.Name, partition, q)
}

// Read returns the partition with the name name. It returns nil if the
// partition does not exist.
func (p *Partitions) Read(ctx context.Context, name string, q *QueryOptions) (*Partition, *QueryMeta, error) {
	return queryOptionalPointer[Partition](ctx, p.c, "/v1/partition/"+name, q)
}

// Delete marks the partition with the name name for delete.
func (p *Partitions) Delete(ctx context.Context, name string, q *WriteOptions) (*WriteMeta, error) {
	return p.c.send(ctx, http.MethodDelete, "/v1/partition/"+name, nil, nil, q)
}

// List returns all the partitions.
func (p *Partitions) List(ctx context.Context, q *QueryOptions) ([]*Partition, *QueryMeta, error) {
	return queryValue[[]*Partition](ctx, p.c, "/v1/partitions", nil, q)
}
