// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/hashicorp/go-metrics"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// errPartitionsNotSupported is the error of a partition create while a
// server of the datacenter cannot read the partitions (ADR-0025).
//
// semscope: allow(NASA-P10-06) a sentinel error.
var errPartitionsNotSupported = errors.New("each server of the datacenter must support partitions before a partition create")

// The metric names of the partition endpoint.
const (
	metricPartitionEndpoint = "partition"
	metricPartitionApply    = "apply"
	metricPartitionRead     = "read"
	metricPartitionList     = "list"
)

// Partition is the RPC endpoint of the admin partitions (ADR-0025).
type Partition struct {
	srv    *Server
	logger *slog.Logger
}

// Apply adds, replaces or marks for delete a partition. A write goes to the
// primary datacenter, because only the primary datacenter has partitions.
// A delete sets DeletedAt; the leader deletes the data of the partition and
// then the partition.
func (p *Partition) Apply(args *structs.PartitionApplyRequest, reply *structs.Partition) error {
	if !p.srv.InPrimaryDatacenter() {
		args.Datacenter = p.srv.config.PrimaryDatacenter
	}
	if done, err := p.srv.ForwardRPC("Partition.Apply", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricPartitionEndpoint, metricPartitionApply}, time.Now())

	args.Partition.Normalize()
	authz, err := p.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}
	if err := acl.PartitionWriteAllowed(authz, args.Partition.Name); err != nil {
		return err
	}

	switch args.Op {
	case structs.PartitionOpUpsert:
		return p.upsert(&args.Partition, reply)
	case structs.PartitionOpDelete:
		return p.markDeleted(args.Partition.Name)
	default:
		return fmt.Errorf("invalid partition operation %q", args.Op)
	}
}

// upsert checks and writes the definition part, and sets reply to the
// stored definition.
func (p *Partition) upsert(part, reply *structs.Partition) error {
	assert.That(part != nil && reply != nil, "upsert needs a partition and a reply")
	if err := part.Verify(); err != nil {
		return err
	}
	part.DeletedAt = nil

	st := p.srv.fsm.State()
	_, existing, err := st.PartitionGet(nil, part.Name)
	if err != nil {
		return err
	}
	if existing != nil && existing.IsDeleted() {
		return acl.ErrPartitionBeingDeleted
	}
	isNew := existing == nil || existing.ModifyIndex == 0
	if isNew && !acl.IsDefaultPartition(part.Name) && !p.srv.serversSupportFeature("ap") {
		return errPartitionsNotSupported
	}
	if applyErr := p.raftApply(&structs.PartitionUpsertRequest{Partition: *part}); applyErr != nil {
		return applyErr
	}
	_, stored, err := p.srv.fsm.State().PartitionGet(nil, part.Name)
	if err != nil {
		return err
	}
	if stored != nil {
		*reply = *stored
	}
	return nil
}

// markDeleted sets DeletedAt of the partition name. It refuses the default
// partition. A delete of a partition that does not exist does nothing.
func (p *Partition) markDeleted(name string) error {
	if acl.IsDefaultPartition(name) {
		return fmt.Errorf("cannot delete the partition %q", acl.DefaultPartitionName)
	}
	_, existing, err := p.srv.fsm.State().PartitionGet(nil, name)
	if err != nil || existing == nil || existing.IsDeleted() {
		return err
	}
	marked := existing.Clone()
	now := time.Now().UTC()
	marked.DeletedAt = &now
	return p.raftApply(&structs.PartitionUpsertRequest{Partition: *marked})
}

// raftApply writes the upsert request through raft.
func (p *Partition) raftApply(req *structs.PartitionUpsertRequest) error {
	resp, err := p.srv.raftApply(structs.PartitionUpsertRequestType, req)
	if err != nil {
		return err
	}
	if respErr, ok := resp.(error); ok {
		return respErr
	}
	return nil
}

// Read gives the partition with the name. The reply has a nil partition
// when the partition does not exist.
func (p *Partition) Read(args *structs.PartitionReadRequest, reply *structs.PartitionResponse) error {
	if done, err := p.srv.ForwardRPC("Partition.Read", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricPartitionEndpoint, metricPartitionRead}, time.Now())

	name := acl.NormalizePartition(args.Name)
	authz, err := p.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}
	if err := acl.PartitionReadAllowed(authz, name); err != nil {
		return err
	}

	return p.srv.blockingQuery(&args.QueryOptions, &reply.QueryMeta,
		func(ws memdb.WatchSet, st *state.Store) error {
			index, part, err := st.PartitionGet(ws, name)
			if err != nil {
				return err
			}
			reply.Index, reply.Partition = index, part
			if part == nil {
				return errNotFound
			}
			return nil
		})
}

// List gives the partitions that the token can read. It sets
// ResultsFilteredByACLs when it removes a partition.
func (p *Partition) List(args *structs.DCSpecificRequest, reply *structs.PartitionListResponse) error {
	if done, err := p.srv.ForwardRPC("Partition.List", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricPartitionEndpoint, metricPartitionList}, time.Now())

	authz, err := p.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}

	return p.srv.blockingQuery(&args.QueryOptions, &reply.QueryMeta,
		func(ws memdb.WatchSet, st *state.Store) error {
			index, all, err := st.PartitionList(ws)
			if err != nil {
				return err
			}
			visible := make([]*structs.Partition, 0, len(all))
			for _, part := range all {
				if acl.PartitionReadAllowed(authz, part.Name) == nil {
					visible = append(visible, part)
				}
			}
			reply.Index, reply.Partitions = index, visible
			reply.ResultsFilteredByACLs = len(visible) != len(all)
			return nil
		})
}
