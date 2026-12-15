// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"

	"github.com/hashicorp/go-memdb"
	"golang.org/x/time/rate"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/logging"
)

// partitionDeletionRound does one delete step for each partition with a
// delete request (ADR-0025 step 5). pending is true when such a partition
// exists. progress is true when a step applied a write. err is the error
// of the end of ctx. Only the primary datacenter has partitions. ws gets
// the watch of the partitions, so a new delete request starts a round.
func (s *Server) partitionDeletionRound(ctx context.Context, limiter *rate.Limiter, ws memdb.WatchSet) (pending, progress bool, err error) {
	if !s.InPrimaryDatacenter() {
		return false, false, nil
	}
	logger := s.loggers.Named(logging.Partition)
	_, parts, err := s.fsm.State().PartitionList(ws)
	if err != nil {
		logger.Warn("cannot list the partitions", "error", err)
		return true, false, nil
	}
	for _, p := range parts {
		if !p.IsDeleted() {
			continue
		}
		pending = true
		if err := limiter.Wait(ctx); err != nil {
			return pending, progress, err
		}
		if stepErr := s.partitionDeleteStep(p.Name); stepErr != nil {
			logger.Warn("cannot delete the data of the partition", "partition", p.Name, "error", stepErr)
			continue
		}
		progress = true
	}
	return pending, progress, nil
}

// partitionDeleteStep does one raft write for the partition name. It
// deletes the data of each namespace of the partition first, then the
// nodes, then the namespaces, and last the partition.
func (s *Server) partitionDeleteStep(name string) error {
	st := s.fsm.State()
	_, namespaces, err := st.NamespaceList(nil, name)
	if err != nil {
		return err
	}
	for _, ns := range namespaces {
		entMeta := acl.NewEnterpriseMetaWithPartition(name, ns.Name)
		entMeta.Normalize()
		if done, dataErr := s.tenancyDataStep(st, &entMeta, true); done || dataErr != nil {
			return dataErr
		}
	}
	ops, err := partitionNodeOps(st, name)
	if err != nil {
		return err
	}
	if len(ops) > 0 {
		return s.applyNamespaceTxn(ops)
	}
	for _, ns := range namespaces {
		if acl.NormalizeNamespace(ns.Name) == "" {
			continue
		}
		return s.raftApplyDelete(structs.NamespaceDeleteRequestType, &structs.NamespaceDeleteRequest{Name: ns.Name, Partition: name})
	}
	if err := s.raftApplyDelete(structs.PartitionDeleteRequestType, &structs.PartitionDeleteRequest{Name: name}); err != nil {
		return err
	}
	s.loggers.Named(logging.Partition).Info("deleted the partition", "partition", name)
	return nil
}

// partitionNodeOps gives at most namespaceDeleteBatchSize delete
// operations for the local nodes of the partition. A node delete also
// deletes the coordinates of the node.
func partitionNodeOps(st *state.Store, partition string) (structs.TxnOps, error) {
	entMeta := acl.NewEnterpriseMetaWithPartition(partition, "")
	_, nodes, err := st.Nodes(nil, &entMeta, "")
	if err != nil {
		return nil, err
	}
	ops := make(structs.TxnOps, 0, min(len(nodes), namespaceDeleteBatchSize))
	for _, n := range nodes[:min(len(nodes), namespaceDeleteBatchSize)] {
		ops = append(ops, &structs.TxnOp{Node: &structs.TxnNodeOp{
			Verb: api.NodeDelete, Node: structs.Node{Node: n.Node, Partition: partition},
		}})
	}
	return ops, nil
}
