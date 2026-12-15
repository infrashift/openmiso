// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func withEnterpriseSchema(_ *memdb.DBSchema) {}

func serviceIndexName(name string, _ *acl.EnterpriseMeta, peerName string) string {
	return peeredIndexEntryName(fmt.Sprintf("service.%s", name), peerName)
}

func serviceKindIndexName(kind structs.ServiceKind, _ *acl.EnterpriseMeta, peerName string) string {
	base := "service_kind." + kind.Normalized()
	return peeredIndexEntryName(base, peerName)
}

func nodeIndexName(name string, _ *acl.EnterpriseMeta, peerName string) string {
	return peeredIndexEntryName(fmt.Sprintf("node.%s", name), peerName)
}

func catalogUpdateNodesIndexes(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta, peerName string) error {
	// overall nodes index for snapshot and ListNodes RPC
	if err := indexUpdateMaxTxn(tx, idx, tableNodes); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	// peered index
	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(tableNodes, peerName)); err != nil {
		return fmt.Errorf("failed updating partitioned+peered index for nodes table: %w", err)
	}

	return nil
}

// catalogUpdateNodeIndexes upserts the max index for a single node
func catalogUpdateNodeIndexes(tx WriteTxn, idx uint64, nodeName string, _ *acl.EnterpriseMeta, peerName string) error {
	// per-node index
	if err := indexUpdateMaxTxn(tx, idx, nodeIndexName(nodeName, nil, peerName)); err != nil {
		return fmt.Errorf("failed updating node index: %w", err)
	}

	return nil
}

// catalogUpdateServicesIndexes sets the services indexes to idx when idx is
// higher. It sets these indexes:
//   - all services
//   - all services in a specified peer (including internal)
func catalogUpdateServicesIndexes(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta, peerName string) error {
	// overall services index for snapshot
	if err := indexUpdateMaxTxn(tx, idx, tableServices); err != nil {
		return fmt.Errorf("failed updating index for services table: %w", err)
	}

	// peered services index
	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(tableServices, peerName)); err != nil {
		return fmt.Errorf("failed updating peered index for services table: %w", err)
	}

	return nil
}

// catalogUpdateServiceKindIndexes sets the indexes of a ServiceKind to idx
// when idx is higher. It sets these indexes:
//   - all services of ServiceKind
//   - all services of ServiceKind in a specified peer (including internal)
func catalogUpdateServiceKindIndexes(tx WriteTxn, idx uint64, kind structs.ServiceKind, _ *acl.EnterpriseMeta, peerName string) error {
	base := "service_kind." + kind.Normalized()
	// service-kind index
	if err := indexUpdateMaxTxn(tx, idx, base); err != nil {
		return fmt.Errorf("failed updating index for service kind: %w", err)
	}

	// peered index
	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(base, peerName)); err != nil {
		return fmt.Errorf("failed updating peered index for service kind: %w", err)
	}
	return nil
}

func catalogUpdateServiceIndexes(tx WriteTxn, idx uint64, serviceName string, _ *acl.EnterpriseMeta, peerName string) error {
	// per-service index
	if err := indexUpdateMaxTxn(tx, idx, serviceIndexName(serviceName, nil, peerName)); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

func catalogUpdateServiceExtinctionIndex(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta, peerName string) error {
	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(indexServiceExtinction, peerName)); err != nil {
		return fmt.Errorf("failed updating missing service extinction peered index: %w", err)
	}
	return nil
}

func catalogUpdateNodeExtinctionIndex(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta, peerName string) error {
	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(indexNodeExtinction, peerName)); err != nil {
		return fmt.Errorf("failed updating missing node extinction peered index: %w", err)
	}
	return nil
}

func catalogInsertNode(tx WriteTxn, node *structs.Node) error {
	// The store keeps the normal form of the partition: "" is the default
	// partition (ADR-0025).
	node.Partition = acl.NormalizePartition(node.Partition)

	// Insert the node and update the index.
	if err := tx.Insert(tableNodes, node); err != nil {
		return fmt.Errorf("failed inserting node: %w", err)
	}

	if err := catalogUpdateNodesIndexes(tx, node.ModifyIndex, node.GetEnterpriseMeta(), node.PeerName); err != nil {
		return fmt.Errorf("failed updating nodes indexes: %w", err)
	}
	if err := catalogUpdateNodeIndexes(tx, node.ModifyIndex, node.Node, node.GetEnterpriseMeta(), node.PeerName); err != nil {
		return fmt.Errorf("failed updating node indexes: %w", err)
	}

	// Health queries include the node data, so set the service indexes of
	// the node. Else a health query can miss a node update.
	if err := updateAllServiceIndexesOfNode(tx, node.ModifyIndex, node.Node, node.GetEnterpriseMeta(), node.PeerName); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

func catalogInsertService(tx WriteTxn, svc *structs.ServiceNode) error {
	// Insert the service and update the index
	if err := tx.Insert(tableServices, svc); err != nil {
		return fmt.Errorf("failed inserting service: %w", err)
	}

	if err := catalogUpdateServicesIndexes(tx, svc.ModifyIndex, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating services indexes: %w", err)
	}

	if err := catalogUpdateServiceIndexes(tx, svc.ModifyIndex, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating service indexes: %w", err)
	}

	if err := catalogUpdateServiceKindIndexes(tx, svc.ModifyIndex, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating service-kind indexes: %w", err)
	}

	// Node catalog queries include the service data, so set the node
	// indexes.
	if err := catalogUpdateNodesIndexes(tx, svc.ModifyIndex, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating nodes indexes: %w", err)
	}
	if err := catalogUpdateNodeIndexes(tx, svc.ModifyIndex, svc.Node, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating node indexes: %w", err)
	}

	return nil
}

func catalogNodesMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexTxn(tx, peeredIndexEntryName(tableNodes, peerName))
}

func catalogNodeMaxIndex(tx ReadTxn, nodeName string, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexTxn(tx, nodeIndexName(nodeName, nil, peerName))
}

func catalogNodeLastExtinctionIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexTxn(tx, peeredIndexEntryName(indexNodeExtinction, peerName))
}

func catalogServicesMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexTxn(tx, peeredIndexEntryName(tableServices, peerName))
}

// catalogServiceMaxIndex gives the index entry of a service.
func catalogServiceMaxIndex(tx ReadTxn, serviceName string, _ *acl.EnterpriseMeta, peerName string) (watchCh <-chan struct{}, raw interface{}, err error) {
	return tx.FirstWatch(tableIndex, indexID, serviceIndexName(serviceName, nil, peerName))
}

func catalogServiceKindMaxIndex(tx ReadTxn, ws memdb.WatchSet, kind structs.ServiceKind, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexWatchTxn(tx, ws, serviceKindIndexName(kind, nil, peerName))
}

// catalogServiceListNoWildcard gives each service instance of the peer in
// the namespace of entMeta.
func catalogServiceListNoWildcard(tx ReadTxn, entMeta *acl.EnterpriseMeta, peerName string) (memdb.ResultIterator, error) {
	q := Query{
		PeerName:       peerName,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(entMeta.PartitionOrDefault()),
	}
	iter, err := tx.Get(tableServices, indexID+"_prefix", q)
	if err != nil {
		return nil, err
	}
	return inTenancy(iter, entMeta.PartitionOrDefault(), entMeta.NamespaceOrDefault()), nil
}

// catalogServiceListByNode gives the service instances of a node in the
// namespace of entMeta. The wildcard namespace gives the instances of each
// namespace.
func catalogServiceListByNode(tx ReadTxn, node string, entMeta *acl.EnterpriseMeta, peerName string, _ bool) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableServices, indexNode, Query{
		Value:          node,
		PeerName:       peerName,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(entMeta.PartitionOrDefault()),
	})
	if err != nil {
		return nil, err
	}
	return inTenancy(iter, entMeta.PartitionOrDefault(), entMeta.NamespaceOrDefault()), nil
}

func catalogServiceLastExtinctionIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string) (interface{}, error) {
	return tx.First(tableIndex, indexID, peeredIndexEntryName(indexServiceExtinction, peerName))
}

func catalogMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string, checks bool) uint64 {
	if checks {
		return maxIndexTxn(tx,
			peeredIndexEntryName(tableChecks, peerName),
			peeredIndexEntryName(tableServices, peerName),
			peeredIndexEntryName(tableNodes, peerName),
		)
	}
	return maxIndexTxn(tx,
		peeredIndexEntryName(tableServices, peerName),
		peeredIndexEntryName(tableNodes, peerName),
	)
}

func catalogMaxIndexWatch(tx ReadTxn, ws memdb.WatchSet, _ *acl.EnterpriseMeta, peerName string, checks bool) uint64 {
	if checks {
		return maxIndexWatchTxn(tx, ws,
			peeredIndexEntryName(tableChecks, peerName),
			peeredIndexEntryName(tableServices, peerName),
			peeredIndexEntryName(tableNodes, peerName),
		)
	}
	return maxIndexWatchTxn(tx, ws,
		peeredIndexEntryName(tableServices, peerName),
		peeredIndexEntryName(tableNodes, peerName),
	)
}

func catalogUpdateCheckIndexes(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta, peerName string) error {
	// update the overall index entry for snapshot
	if err := indexUpdateMaxTxn(tx, idx, tableChecks); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	if err := indexUpdateMaxTxn(tx, idx, peeredIndexEntryName(tableChecks, peerName)); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

func catalogChecksMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta, peerName string) uint64 {
	return maxIndexTxn(tx, peeredIndexEntryName(tableChecks, peerName))
}

// catalogListChecksByNode gives the checks of the node of q in the namespace
// of q. The node index has no namespace, so a filter removes the checks of
// the other namespaces.
func catalogListChecksByNode(tx ReadTxn, q Query) (memdb.ResultIterator, error) {
	iter, err := tx.Get(tableChecks, indexNode, q)
	if err != nil {
		return nil, err
	}
	return inTenancy(iter, q.PartitionOrDefault(), q.NamespaceOrDefault()), nil
}

func catalogInsertCheck(tx WriteTxn, chk *structs.HealthCheck, idx uint64) error {
	// Insert the check
	if err := tx.Insert(tableChecks, chk); err != nil {
		return fmt.Errorf("failed inserting check: %w", err)
	}

	if err := catalogUpdateCheckIndexes(tx, idx, &chk.EnterpriseMeta, chk.PeerName); err != nil {
		return err
	}

	return nil
}

// validateRegisterRequestTxn checks the namespaces of a register request.
// The FSM calls it for each register request.
func validateRegisterRequestTxn(tx ReadTxn, req *structs.RegisterRequest, _ bool) error {
	return checkRegisterNamespacesTxn(tx, req)
}

// ValidateRegisterRequest checks the partition and the namespaces of a
// register request. It gives the partition of the node and the namespace of the
// service, or of the first check when the request has no service. The caller
// uses them to find the stored objects that the request replaces.
func (s *Store) ValidateRegisterRequest(req *structs.RegisterRequest) (*acl.EnterpriseMeta, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()
	if err := checkRegisterNamespacesTxn(tx, req); err != nil {
		return nil, err
	}
	var namespace string
	switch {
	case req.Service != nil:
		namespace = req.Service.NamespaceOrEmpty()
	case req.Check != nil:
		namespace = req.Check.NamespaceOrEmpty()
	case len(req.Checks) > 0:
		namespace = req.Checks[0].NamespaceOrEmpty()
	}
	entMeta := acl.NewEnterpriseMetaWithPartition(req.PartitionOrEmpty(), namespace)
	return &entMeta, nil
}

// checkRegisterNamespacesTxn gives an error when the request, its service or
// one of its checks names a namespace that cannot accept writes. See
// namespaceWriteCheckTxn.
func checkRegisterNamespacesTxn(tx ReadTxn, req *structs.RegisterRequest) error {
	metas := []*acl.EnterpriseMeta{&req.EnterpriseMeta}
	if req.Service != nil {
		// A service instance is in the partition of its node (ADR-0025).
		if !acl.EqualPartitions(req.PartitionOrDefault(), req.Service.PartitionOrDefault()) {
			return fmt.Errorf("service partition %q does not match node partition %q",
				req.Service.PartitionOrDefault(), req.PartitionOrDefault())
		}
		metas = append(metas, &req.Service.EnterpriseMeta)
	}
	if req.Check != nil {
		metas = append(metas, &req.Check.EnterpriseMeta)
	}
	for _, chk := range req.Checks {
		metas = append(metas, &chk.EnterpriseMeta)
	}
	for _, m := range metas {
		if req.PeerName != "" {
			if err := importWriteCheckTxn(tx, m); err != nil {
				return err
			}
			continue
		}
		if err := namespaceWriteCheckTxn(tx, m); err != nil {
			return err
		}
	}
	return nil
}

// importWriteCheckTxn checks the tenancy of an import from a peer. It gives an
// error when the partition does not accept writes, or when the name of the
// namespace is not valid.
// The namespace is a name of the peer, so it does not need to exist here
// (ADR-0025).
func importWriteCheckTxn(tx ReadTxn, entMeta *acl.EnterpriseMeta) error {
	if err := partitionWriteCheckTxn(tx, entMeta.PartitionOrEmpty()); err != nil {
		return err
	}
	if entMeta.NamespaceOrEmpty() == acl.WildcardName {
		return fmt.Errorf("%w %q: a write cannot use the wildcard", acl.ErrInvalidNamespaceName, acl.WildcardName)
	}
	return acl.CheckPeerNamespace(entMeta)
}

func indexFromKindServiceName(arg interface{}) ([]byte, error) {
	var b indexBuilder

	switch n := arg.(type) {
	case KindServiceNameQuery:
		b.String(strings.ToLower(string(n.Kind)))
		b.String(strings.ToLower(n.Name))
		addTenancy(&b, n.PartitionOrDefault(), n.NamespaceOrDefault())
		return b.Bytes(), nil

	case *KindServiceName:
		b.String(strings.ToLower(string(n.Kind)))
		b.String(strings.ToLower(n.Service.Name))
		addTenancy(&b, n.PartitionOrDefault(), n.NamespaceOrDefault())
		return b.Bytes(), nil

	default:
		return nil, fmt.Errorf("type must be KindServiceNameQuery or *KindServiceName: %T", arg)
	}
}

// updateKindServiceNamesIndex sets the index of the service names of a kind.
func updateKindServiceNamesIndex(tx WriteTxn, idx uint64, kind structs.ServiceKind, _ acl.EnterpriseMeta) error {
	if err := indexUpdateMaxTxn(tx, idx, kindServiceNameIndexName(kind.Normalized())); err != nil {
		return fmt.Errorf("failed updating %s table index: %w", tableKindServiceNames, err)
	}
	return nil
}

func indexFromPeeredServiceName(psn structs.PeeredServiceName) ([]byte, error) {
	peer := structs.LocalPeerKeyword
	if psn.Peer != "" {
		// This prefix is unusual but necessary for reads which want
		// to isolate peered resources.
		// This allows you to prefix query for "peer:":
		//   internal/name
		//   peer:peername/name
		peer = "peer:" + psn.Peer
	}

	var b indexBuilder
	b.String(strings.ToLower(peer))
	b.String(strings.ToLower(psn.ServiceName.Name))
	addTenancy(&b, psn.ServiceName.PartitionOrDefault(), psn.ServiceName.NamespaceOrDefault())
	return b.Bytes(), nil
}
