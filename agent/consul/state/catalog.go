// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	stdmaps "maps"
	"net"
	"reflect"
	"slices"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/lib/maps"
	"github.com/infrashift/openmiso/types"
)

const (
	// indexServiceExtinction holds the raft index of the last delete of the
	// last instance of a service. A query that waits on a service that does
	// not exist uses it.
	indexServiceExtinction = "service_last_extinction"

	// indexNodeExtinction holds the raft index of the last delete of a
	// node. A query that waits on a node that does not exist uses it.
	indexNodeExtinction = "node_last_extinction"

	// minUUIDLookupLen is the shortest node name that the store also tries
	// as the prefix of a node ID.
	minUUIDLookupLen = 2
)

// ErrNodeNotFound tells that the store has no node with the name.
// semscope: allow(NASA-P10-06) a sentinel error.
var ErrNodeNotFound = errors.New("node not found")

// startingVirtualIP gives the first address of the virtual IP range. The
// range goes from startingVirtualIP to startingVirtualIP plus
// virtualIPMaxOffset.
func startingVirtualIP() net.IP {
	return net.IP{240, 0, 0, 0}
}

// virtualIPMaxOffset gives the largest offset in the virtual IP range.
func virtualIPMaxOffset() net.IP {
	return net.IP{15, 255, 255, 254}
}

// resizeNodeLookupKey removes the last character of a key with an odd
// length. A node ID prefix of hex digits must have an even length.
func resizeNodeLookupKey(s string) string {
	if len(s)%2 != 0 {
		return s[:len(s)-1]
	}
	return s
}

// Nodes gives an iterator over each node, for a snapshot.
func (s *Snapshot) Nodes() (memdb.ResultIterator, error) {
	return s.tx.Get(tableNodes, indexID)
}

// Services gives an iterator over the services of a node, for a snapshot.
func (s *Snapshot) Services(node string, entMeta *acl.EnterpriseMeta, peerName string) (memdb.ResultIterator, error) {
	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	return s.tx.Get(tableServices, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
}

// Checks gives an iterator over the checks of a node, for a snapshot.
func (s *Snapshot) Checks(node string, entMeta *acl.EnterpriseMeta, peerName string) (memdb.ResultIterator, error) {
	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	return s.tx.Get(tableChecks, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
}

// ServiceVirtualIPs gives an iterator over the virtual IPs of the services,
// for a snapshot.
func (s *Snapshot) ServiceVirtualIPs() (memdb.ResultIterator, error) {
	return s.tx.Get(tableServiceVirtualIPs, indexID)
}

// FreeVirtualIPs gives an iterator over the free virtual IPs, for a
// snapshot.
func (s *Snapshot) FreeVirtualIPs() (memdb.ResultIterator, error) {
	return s.tx.Get(tableFreeVirtualIPs, indexID)
}

// Registration restores a node with its service and its checks in the
// restore transaction.
func (s *Restore) Registration(idx uint64, req *structs.RegisterRequest) error {
	return s.store.ensureRegistrationTxn(s.tx, idx, true, req, true)
}

// ServiceVirtualIP restores the virtual IP of a service. The table holds a
// copy of req.
func (s *Restore) ServiceVirtualIP(req *ServiceVirtualIP) error {
	if err := s.tx.Insert(tableServiceVirtualIPs, *req); err != nil {
		return err
	}
	return updateVirtualIPMaxIndexes(s.tx, req.ModifyIndex, req.Service.ServiceName.PartitionOrDefault(), req.Service.Peer)
}

// FreeVirtualIP restores a free virtual IP.
func (s *Restore) FreeVirtualIP(req FreeVirtualIP) error {
	return s.tx.Insert(tableFreeVirtualIPs, req)
}

// EnsureRegistration writes a node with its service and its checks in one
// transaction.
func (s *Store) EnsureRegistration(idx uint64, req *structs.RegisterRequest) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.ensureRegistrationTxn(tx, idx, false, req, false); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureCheckIfNodeMatches writes a check of a registration. The check must
// have the node, the partition and the peer name of the registration.
func (s *Store) ensureCheckIfNodeMatches(
	tx WriteTxn,
	idx uint64,
	preserveIndexes bool,
	req *structs.RegisterRequest,
	check *structs.HealthCheck,
) error {
	nodePartition := req.PartitionOrDefault()
	if !strings.EqualFold(check.PeerName, req.PeerName) {
		return fmt.Errorf("check peer name %q does not match node peer name %q", check.PeerName, req.PeerName)
	}
	if !strings.EqualFold(check.Node, req.Node) || !acl.EqualPartitions(nodePartition, check.PartitionOrDefault()) {
		return fmt.Errorf("check node %q does not match node %q",
			printNodeName(check.Node, check.PartitionOrDefault()),
			printNodeName(req.Node, nodePartition),
		)
	}
	if err := s.ensureCheckTxn(tx, idx, preserveIndexes, check); err != nil {
		return fmt.Errorf("failed inserting check on node %q: %w", printNodeName(check.Node, check.PartitionOrDefault()), err)
	}
	return nil
}

// printNodeName gives the node name with its partition. It gives only the
// name for the default partition.
func printNodeName(nodeName, partition string) string {
	if acl.IsDefaultPartition(partition) {
		return nodeName
	}
	return partition + "/" + nodeName
}

// ensureRegistrationTxn writes a node with its service and its checks in tx.
// It writes the node and the service only when they change. Then no watch
// fires and no index changes without a reason.
func (s *Store) ensureRegistrationTxn(tx WriteTxn, idx uint64, preserveIndexes bool, req *structs.RegisterRequest, restore bool) error {
	if err := setRegistrationPeerNames(req); err != nil {
		return err
	}
	if err := validateRegisterRequestTxn(tx, req, restore); err != nil {
		return err
	}
	if err := s.ensureRegistrationNodeTxn(tx, idx, preserveIndexes, req); err != nil {
		return err
	}
	if err := ensureRegistrationServiceTxn(tx, idx, preserveIndexes, req); err != nil {
		return err
	}
	if req.Check != nil {
		if err := s.ensureCheckIfNodeMatches(tx, idx, preserveIndexes, req, req.Check); err != nil {
			return err
		}
	}
	for _, check := range req.Checks {
		if err := s.ensureCheckIfNodeMatches(tx, idx, preserveIndexes, req, check); err != nil {
			return err
		}
	}
	return nil
}

// ensureRegistrationNodeTxn writes the node of a registration when the
// registration changes the node.
func (s *Store) ensureRegistrationNodeTxn(tx WriteTxn, idx uint64, preserveIndexes bool, req *structs.RegisterRequest) error {
	node := &structs.Node{
		ID:              req.ID,
		Node:            req.Node,
		Address:         req.Address,
		Datacenter:      req.Datacenter,
		Partition:       req.PartitionOrDefault(),
		TaggedAddresses: req.TaggedAddresses,
		Meta:            req.NodeMeta,
		PeerName:        req.PeerName,
		Locality:        req.Locality,
	}
	if preserveIndexes {
		node.CreateIndex = req.CreateIndex
		node.ModifyIndex = req.ModifyIndex
	}

	existing, err := tx.First(tableNodes, indexID, Query{
		Value:          node.Node,
		EnterpriseMeta: *node.GetEnterpriseMeta(),
		PeerName:       node.PeerName,
	})
	if err != nil {
		return fmt.Errorf("node lookup failed: %w", err)
	}
	if existing != nil && !req.ChangesNode(asType[*structs.Node](existing)) {
		return nil
	}
	if err := s.ensureNodeTxn(tx, idx, preserveIndexes, node); err != nil {
		return fmt.Errorf("failed inserting node: %w", err)
	}
	return nil
}

// ensureRegistrationServiceTxn writes the service of a registration when the
// registration changes the service.
func ensureRegistrationServiceTxn(tx WriteTxn, idx uint64, preserveIndexes bool, req *structs.RegisterRequest) error {
	if req.Service == nil {
		return nil
	}
	existing, err := tx.First(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: req.Service.EnterpriseMeta,
		Node:           req.Node,
		Service:        req.Service.ID,
		PeerName:       req.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed service lookup: %w", err)
	}
	if existing != nil && asType[*structs.ServiceNode](existing).ToNodeService().IsSame(req.Service) {
		return nil
	}
	if err := ensureServiceTxn(tx, idx, req.Node, preserveIndexes, req.Service); err != nil {
		return fmt.Errorf("failed inserting service: %w", err)
	}
	return nil
}

// setRegistrationPeerNames gives the peer name of a registration to its
// service and its checks when they have no peer name. Then it checks that
// the node, the service and the checks have the same peer name.
func setRegistrationPeerNames(req *structs.RegisterRequest) error {
	checks := req.Checks
	if req.Check != nil {
		checks = append([]*structs.HealthCheck{req.Check}, req.Checks...)
	}
	if req.Service != nil {
		if req.Service.PeerName == "" {
			req.Service.PeerName = req.PeerName
		}
		if req.Service.PeerName != req.PeerName {
			return errRegistrationPeerNames
		}
	}
	for _, chk := range checks {
		if chk.PeerName == "" {
			chk.PeerName = req.PeerName
		}
		if chk.PeerName != req.PeerName {
			return errRegistrationPeerNames
		}
	}
	return nil
}

// errRegistrationPeerNames tells that a registration has more than one peer
// name.
// semscope: allow(NASA-P10-06) a sentinel error.
var errRegistrationPeerNames = errors.New("cannot register services and checks for multiple peer names in one registration request")

// EnsureNode writes a node.
func (s *Store) EnsureNode(idx uint64, node *structs.Node) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.ensureNodeTxn(tx, idx, false, node); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureNoNodeWithSimilarNameTxn checks that no other healthy node has the
// name of node in a different case. When allowClashWithoutID is true, a node
// without an ID does not reserve its name.
func ensureNoNodeWithSimilarNameTxn(tx ReadTxn, node *structs.Node, allowClashWithoutID bool) error {
	q := Query{
		PeerName:       node.PeerName,
		EnterpriseMeta: *node.GetEnterpriseMeta(),
	}
	enodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return fmt.Errorf("cannot lookup all nodes: %w", err)
	}
	for raw := enodes.Next(); raw != nil; raw = enodes.Next() {
		enode := asType[*structs.Node](raw)
		if !strings.EqualFold(node.Node, enode.Node) || node.ID == enode.ID {
			continue
		}
		if enode.ID == "" && allowClashWithoutID {
			continue
		}
		healthy, healthErr := nodeIsHealthy(tx, enode, node.GetEnterpriseMeta())
		if healthErr != nil {
			return healthErr
		}
		if healthy {
			return fmt.Errorf("node name %s is reserved by node %s with name %s (%s)", node.Node, enode.ID, enode.Node, enode.Address)
		}
	}
	return nil
}

// nodeIsHealthy tells if the serf health check of a node is not critical. A
// node without a serf health check is not healthy, because the agent of the
// node does not manage it.
func nodeIsHealthy(tx ReadTxn, enode *structs.Node, entMeta *acl.EnterpriseMeta) (bool, error) {
	check, err := tx.First(tableChecks, indexID, NodeCheckQuery{
		EnterpriseMeta: *entMeta,
		Node:           enode.Node,
		CheckID:        string(structs.SerfCheckID),
		PeerName:       enode.PeerName,
	})
	if err != nil {
		return false, fmt.Errorf("cannot get status of node %s: %w", enode.Node, err)
	}
	serfCheck, ok := check.(*structs.HealthCheck)
	return ok && serfCheck.Status != api.HealthCritical, nil
}

// ensureNodeCASTxn writes a node only when the CAS index of the node matches
// the stored node. A CAS index of 0 writes the node only when it does not
// exist. It tells if the write occurred.
func (s *Store) ensureNodeCASTxn(tx WriteTxn, idx uint64, node *structs.Node) (bool, error) {
	existing, err := getNodeTxn(tx, node.Node, node.GetEnterpriseMeta(), node.PeerName)
	if err != nil {
		return false, err
	}
	var storedIndex uint64
	if existing != nil {
		storedIndex = existing.ModifyIndex
	}
	if (existing == nil) != (node.ModifyIndex == 0) || node.ModifyIndex != storedIndex {
		return false, nil
	}
	if err := s.ensureNodeTxn(tx, idx, false, node); err != nil {
		return false, err
	}
	return true, nil
}

// ensureNodeTxn writes a node in tx. A node with the ID of a stored node and
// a different name renames the stored node.
func (s *Store) ensureNodeTxn(tx WriteTxn, idx uint64, preserveIndexes bool, node *structs.Node) error {
	if err := partitionWriteCheckTxn(tx, node.GetEnterpriseMeta().PartitionOrEmpty()); err != nil {
		return err
	}
	n, err := s.storedNodeForWriteTxn(tx, idx, node)
	if err != nil {
		return err
	}
	switch {
	case n != nil:
		node.CreateIndex = n.CreateIndex
		node.ModifyIndex = n.ModifyIndex
		if node.IsSame(n) {
			return nil
		}
		node.ModifyIndex = idx
	case !preserveIndexes || node.CreateIndex == 0:
		// A restore keeps the saved indexes. A new node gets idx.
		node.CreateIndex = idx
		node.ModifyIndex = idx
	}
	return catalogInsertNode(tx, node)
}

// storedNodeForWriteTxn gives the stored node that a write of node replaces,
// or nil. It first looks up the ID of node. When the stored node with that
// ID has a different name, it deletes that node, because the write renames
// it. When no node has the ID, it looks up the name of node.
func (s *Store) storedNodeForWriteTxn(tx WriteTxn, idx uint64, node *structs.Node) (*structs.Node, error) {
	if node.ID != "" {
		n, err := s.storedNodeByIDTxn(tx, idx, node)
		if err != nil || n != nil {
			return n, err
		}
	}
	existing, err := tx.First(tableNodes, indexID, Query{
		Value:          node.Node,
		EnterpriseMeta: *node.GetEnterpriseMeta(),
		PeerName:       node.PeerName,
	})
	if err != nil {
		return nil, fmt.Errorf("node name lookup failed: %w", err)
	}
	if existing == nil {
		return nil, nil
	}
	return asType[*structs.Node](existing), nil
}

// storedNodeByIDTxn gives the stored node with the ID of node, or nil. When
// the names differ, it deletes the stored node. It still gives that node, so
// the renamed node keeps the create index of the stored node.
func (s *Store) storedNodeByIDTxn(tx WriteTxn, idx uint64, node *structs.Node) (*structs.Node, error) {
	assert.That(node.ID != "", "a lookup by ID has a node ID")
	existing, err := getNodeIDTxn(tx, node.ID, node.GetEnterpriseMeta(), node.PeerName)
	if err != nil {
		return nil, fmt.Errorf("node lookup failed: %w", err)
	}
	if existing == nil {
		// A node without an ID can get an ID. Its name is free for this
		// node.
		if dupErr := ensureNoNodeWithSimilarNameTxn(tx, node, true); dupErr != nil {
			return nil, fmt.Errorf("error while renaming node ID: %q: %w", node.ID, dupErr)
		}
		return nil, nil
	}
	if strings.EqualFold(existing.Node, node.Node) {
		return existing, nil
	}
	if dupErr := ensureNoNodeWithSimilarNameTxn(tx, node, false); dupErr != nil {
		return nil, fmt.Errorf("error while renaming node ID: %q (%s): %w", node.ID, node.Address, dupErr)
	}
	if delErr := s.deleteNodeTxn(tx, idx, existing.Node, existing.GetEnterpriseMeta(), existing.PeerName); delErr != nil {
		return nil, fmt.Errorf("error while renaming node ID: %q (%s) from %s to %s: %w",
			node.ID, node.Address, existing.Node, node.Node, delErr)
	}
	return existing, nil
}

// GetNode gives the node with a name or an ID.
func (s *Store) GetNode(nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.Node, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogNodesMaxIndex(tx, entMeta, peerName)
	node, err := getNodeTxn(tx, nodeNameOrID, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("node lookup failed: %w", err)
	}
	return idx, node, nil
}

// getNodeTxn gives the node with a name, or nil.
func getNodeTxn(tx ReadTxn, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.Node, error) {
	node, err := tx.First(tableNodes, indexID, Query{
		Value:          nodeNameOrID,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, fmt.Errorf("node lookup failed: %w", err)
	}
	if node == nil {
		return nil, nil
	}
	return asType[*structs.Node](node), nil
}

// getNodeIDTxn gives the first node with an ID that starts with id, or nil.
func getNodeIDTxn(tx ReadTxn, id types.NodeID, entMeta *acl.EnterpriseMeta, peerName string) (*structs.Node, error) {
	node, err := tx.First(tableNodes, indexUUID+"_prefix", Query{
		Value:          string(id),
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, fmt.Errorf("node lookup by ID failed: %w", err)
	}
	if node == nil {
		return nil, nil
	}
	return asType[*structs.Node](node), nil
}

// GetNodeID gives the node with an ID.
func (s *Store) GetNodeID(id types.NodeID, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.Node, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogNodesMaxIndex(tx, entMeta, peerName)
	node, err := getNodeIDTxn(tx, id, entMeta, peerName)
	return idx, node, err
}

// Nodes gives each node of a partition and a peer.
func (s *Store) Nodes(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.Nodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogNodesMaxIndex(tx, entMeta, peerName)
	q := Query{
		PeerName:       peerName,
		EnterpriseMeta: *entMeta,
	}
	nodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	ws.Add(nodes.WatchCh())

	var results structs.Nodes
	for raw := nodes.Next(); raw != nil; raw = nodes.Next() {
		results = append(results, asType[*structs.Node](raw))
	}
	return idx, results, nil
}

// NodesByMeta gives each node with all of the metadata key and value pairs
// of filters. An empty filters map gives no node.
func (s *Store) NodesByMeta(ws memdb.WatchSet, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.Nodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogNodesMaxIndex(tx, entMeta, peerName)
	if len(filters) == 0 {
		return idx, nil, nil
	}

	// The index finds the nodes with one pair. The loop applies all pairs.
	firstKey := anyKey(filters)
	nodes, err := tx.Get(tableNodes, indexMeta, KeyValueQuery{
		Key:            firstKey,
		Value:          filters[firstKey],
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	ws.Add(nodes.WatchCh())

	var results structs.Nodes
	for raw := nodes.Next(); raw != nil; raw = nodes.Next() {
		n := asType[*structs.Node](raw)
		if len(filters) <= 1 || structs.SatisfiesMetaFilters(n.Meta, filters) {
			results = append(results, n)
		}
	}
	return idx, results, nil
}

// DeleteNode deletes a node with its services, checks, coordinates and
// sessions.
func (s *Store) DeleteNode(idx uint64, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	if err := s.deleteNodeTxn(tx, idx, nodeName, entMeta, peerName); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteNodeCASTxn deletes a node only when its last write index is cidx. It
// tells if the delete occurred.
func (s *Store) deleteNodeCASTxn(tx WriteTxn, idx, cidx uint64, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) (bool, error) {
	node, err := getNodeTxn(tx, nodeName, entMeta, peerName)
	if err != nil {
		return false, err
	}
	if node == nil || node.ModifyIndex != cidx {
		return false, nil
	}
	if err := s.deleteNodeTxn(tx, idx, nodeName, entMeta, peerName); err != nil {
		return false, err
	}
	return true, nil
}

// deleteNodeTxn deletes a node in tx with its services, checks, coordinates
// and sessions. It does nothing when the node does not exist.
func (s *Store) deleteNodeTxn(tx WriteTxn, idx uint64, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          nodeName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	nodeRaw, err := tx.First(tableNodes, indexID, q)
	if err != nil {
		return fmt.Errorf("node lookup failed: %w", err)
	}
	if nodeRaw == nil {
		return nil
	}
	if err := s.deleteNodeServicesTxn(tx, idx, q); err != nil {
		return err
	}
	if err := s.deleteNodeChecksTxn(tx, idx, q); err != nil {
		return err
	}
	if peerName == "" {
		if err := deleteNodeCoordinatesTxn(tx, idx, nodeName, entMeta); err != nil {
			return err
		}
	}
	if err := deleteNodeRowTxn(tx, idx, asType[*structs.Node](nodeRaw), nodeName, entMeta); err != nil {
		return err
	}
	if peerName == "" {
		return s.deleteNodeSessionsTxn(tx, idx, nodeName, entMeta)
	}
	return nil
}

// deleteNodeServicesTxn deletes each service of the node of q.
func (s *Store) deleteNodeServicesTxn(tx WriteTxn, idx uint64, q Query) error {
	services, err := tx.Get(tableServices, indexNode, q)
	if err != nil {
		return fmt.Errorf("failed service lookup: %w", err)
	}
	var deleteServices []*structs.ServiceNode
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw)
		deleteServices = append(deleteServices, svc)
		if err := catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
		if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
	}
	// Delete after the loop, because a delete changes the iterator.
	for _, svc := range deleteServices {
		if err := s.deleteServiceTxn(tx, idx, q.Value, svc.ServiceID, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
	}
	return nil
}

// deleteNodeChecksTxn deletes each check of the node of q. The delete of a
// check also deletes the sessions of the check.
func (s *Store) deleteNodeChecksTxn(tx WriteTxn, idx uint64, q Query) error {
	checks, err := tx.Get(tableChecks, indexNode, q)
	if err != nil {
		return fmt.Errorf("failed check lookup: %w", err)
	}
	var deleteChecks []*structs.HealthCheck
	for raw := checks.Next(); raw != nil; raw = checks.Next() {
		deleteChecks = append(deleteChecks, asType[*structs.HealthCheck](raw))
	}
	// Delete after the loop, because a delete changes the iterator.
	for _, chk := range deleteChecks {
		if err := s.deleteCheckTxn(tx, idx, q.Value, chk.CheckID, &chk.EnterpriseMeta, chk.PeerName); err != nil {
			return err
		}
	}
	return nil
}

// deleteNodeCoordinatesTxn deletes each coordinate of a local node.
func deleteNodeCoordinatesTxn(tx WriteTxn, idx uint64, nodeName string, entMeta *acl.EnterpriseMeta) error {
	coords, err := tx.Get(tableCoordinates, indexNode, Query{
		Value:          nodeName,
		EnterpriseMeta: *entMeta,
		PeerName:       structs.DefaultPeerKeyword,
	})
	if err != nil {
		return fmt.Errorf("failed coordinate lookup: %w", err)
	}
	var coordsToDelete []*structs.Coordinate
	for raw := coords.Next(); raw != nil; raw = coords.Next() {
		coordsToDelete = append(coordsToDelete, asType[*structs.Coordinate](raw))
	}
	for _, coord := range coordsToDelete {
		if err := deleteCoordinateTxn(tx, idx, coord); err != nil {
			return fmt.Errorf("failed deleting coordinate: %w", err)
		}
	}
	return nil
}

// deleteNodeRowTxn deletes the row of a node and its index entry, and sets
// the node indexes.
func deleteNodeRowTxn(tx WriteTxn, idx uint64, node *structs.Node, nodeName string, entMeta *acl.EnterpriseMeta) error {
	if err := tx.Delete(tableNodes, node); err != nil {
		return fmt.Errorf("failed deleting node: %w", err)
	}
	if err := catalogUpdateNodesIndexes(tx, idx, entMeta, node.PeerName); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	indexName := nodeIndexName(nodeName, entMeta, node.PeerName)
	if err := tx.Delete(tableIndex, &IndexEntry{Key: indexName}); err != nil {
		return fmt.Errorf("failed deleting nodeIndex %q: %w", indexName, err)
	}
	return catalogUpdateNodeExtinctionIndex(tx, idx, entMeta, node.PeerName)
}

// deleteNodeSessionsTxn deletes each session of a local node.
func (s *Store) deleteNodeSessionsTxn(tx WriteTxn, idx uint64, nodeName string, entMeta *acl.EnterpriseMeta) error {
	sessions, err := allNodeSessionsTxn(tx, nodeName, entMeta.PartitionOrDefault())
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if err := s.deleteSessionTxn(tx, idx, session.ID, &session.EnterpriseMeta); err != nil {
			return fmt.Errorf("failed to delete session '%s': %w", session.ID, err)
		}
	}
	return nil
}

// EnsureService writes a service instance of a node.
func (s *Store) EnsureService(idx uint64, node string, svc *structs.NodeService) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := ensureServiceTxn(tx, idx, node, false, svc); err != nil {
		return err
	}
	return tx.Commit()
}

// errCASCompareFailed tells that a CAS write did not occur, because the CAS
// index did not match.
// semscope: allow(NASA-P10-06) a sentinel error.
var errCASCompareFailed = errors.New("compare-and-set: comparison failed")

// ensureServiceCASTxn writes a service instance only when the CAS index of
// svc matches the stored instance. A CAS index of 0 writes the instance only
// when it does not exist. It gives errCASCompareFailed when the write does
// not occur.
func ensureServiceCASTxn(tx WriteTxn, idx uint64, node string, svc *structs.NodeService) error {
	existing, err := tx.First(tableServices, indexID,
		NodeServiceQuery{
			EnterpriseMeta: svc.EnterpriseMeta,
			Node:           node,
			Service:        svc.ID,
			PeerName:       svc.PeerName,
		})
	if err != nil {
		return fmt.Errorf("failed service lookup: %w", err)
	}
	var storedIndex uint64
	if existing != nil {
		storedIndex = asType[*structs.ServiceNode](existing).ModifyIndex
	}
	if (existing == nil) != (svc.ModifyIndex == 0) || svc.ModifyIndex != storedIndex {
		return errCASCompareFailed
	}
	return ensureServiceTxn(tx, idx, node, false, svc)
}

// ensureServiceTxn writes a service instance of a node in tx. It also writes
// the gateway links, the service names and the virtual IPs of the instance.
// It can add virtual IP addresses to the tagged addresses of svc.
func ensureServiceTxn(tx WriteTxn, idx uint64, node string, preserveIndexes bool, svc *structs.NodeService) error {
	existing, err := tx.First(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: svc.EnterpriseMeta,
		Node:           node,
		Service:        svc.ID,
		PeerName:       svc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed service lookup: %w", err)
	}
	if metaErr := structs.ValidateServiceMetadata(svc.Kind, svc.Meta, false); metaErr != nil {
		return fmt.Errorf("invalid service meta for node %s and serviceID %s: %w", node, svc.ID, metaErr)
	}
	if svc.PeerName == "" {
		if linkErr := linkLocalServiceTxn(tx, idx, svc); linkErr != nil {
			return linkErr
		}
	}
	if svc.Kind == structs.ServiceKindConnectProxy || svc.Connect.Native {
		if connectErr := linkConnectServiceTxn(tx, idx, svc); connectErr != nil {
			return connectErr
		}
	}
	if svc.PeerName == "" && svc.Kind == structs.ServiceKindTerminatingGateway {
		if vipErr := addTermGatewayVirtualIPsTxn(tx, idx, svc); vipErr != nil {
			return vipErr
		}
	}
	var stored *structs.ServiceNode
	if existing != nil {
		stored = asType[*structs.ServiceNode](existing)
	}
	return writeServiceNodeTxn(tx, idx, node, preserveIndexes, svc, stored)
}

// linkLocalServiceTxn links a typical local service to the gateways that
// name it or that have a wildcard for it. It also writes the service name
// of the kind of svc.
func linkLocalServiceTxn(tx WriteTxn, idx uint64, svc *structs.NodeService) error {
	assert.That(svc.PeerName == "", "only a local service has gateway links")
	// A gateway does not link to the servers or to a service of another
	// kind. A gateway link makes the kind of the name a service.
	if svc.Kind == structs.ServiceKindTypical && svc.Service != structs.ConsulServiceName {
		sn := structs.NewServiceName(svc.Service, &svc.EnterpriseMeta)
		if err := checkGatewayWildcardsAndUpdate(tx, idx, &sn, svc, structs.GatewayServiceKindService); err != nil {
			return fmt.Errorf("failed updating gateway mapping: %w", err)
		}
		if err := setGatewayServiceKind(tx, idx, &sn, structs.GatewayServiceKindService); err != nil {
			return fmt.Errorf("failed updating gateway mapping: %w", err)
		}
	}
	if err := upsertKindServiceName(tx, idx, svc.Kind, svc.CompoundServiceName()); err != nil {
		return fmt.Errorf("failed to persist service name: %w", err)
	}
	return nil
}

// linkConnectServiceTxn links the service of a connect proxy or a connect
// native instance to the gateways with a wildcard for it. It writes the
// connect-enabled service name, and it adds the virtual IP of the service
// to the tagged addresses of svc.
func linkConnectServiceTxn(tx WriteTxn, idx uint64, svc *structs.NodeService) error {
	service := svc.Service
	if svc.Kind == structs.ServiceKindConnectProxy {
		service = svc.Proxy.DestinationServiceName
	}
	sn := structs.ServiceName{Name: service, EnterpriseMeta: svc.EnterpriseMeta}
	if err := checkGatewayWildcardsAndUpdate(tx, idx, &sn, svc, structs.GatewayServiceKindService); err != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", err)
	}
	if sn.Name == "" {
		return nil
	}
	if svc.PeerName == "" {
		if err := upsertKindServiceName(tx, idx, structs.ServiceKindConnectEnabled, sn); err != nil {
			return fmt.Errorf("failed to persist service name as connect-enabled: %w", err)
		}
	}
	supported, err := virtualIPsSupported(tx, nil)
	if err != nil || !supported {
		return err
	}
	psn := structs.PeeredServiceName{Peer: svc.PeerName, ServiceName: sn}
	vip, err := assignServiceVirtualIP(tx, idx, psn)
	if err != nil {
		return fmt.Errorf("failed updating virtual IP: %w", err)
	}
	if svc.TaggedAddresses == nil {
		svc.TaggedAddresses = make(map[string]structs.ServiceAddress)
	}
	svc.TaggedAddresses[structs.TaggedAddressVirtualIP] = structs.ServiceAddress{Address: vip, Port: svc.Port}
	return nil
}

// addTermGatewayVirtualIPsTxn adds the virtual IPs of the services of a
// terminating gateway to the tagged addresses of the gateway instance svc.
func addTermGatewayVirtualIPsTxn(tx WriteTxn, idx uint64, svc *structs.NodeService) error {
	supported, err := terminatingGatewayVirtualIPsSupported(tx, nil)
	if err != nil || !supported {
		return err
	}
	_, conf, err := configEntryTxn(tx, nil, structs.TerminatingGateway, svc.Service, &svc.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed to retrieve terminating gateway config: %w", err)
	}
	if conf == nil {
		return nil
	}
	termGatewayConf, ok := conf.(*structs.TerminatingGatewayConfigEntry)
	assert.That(ok, "a terminating gateway entry has the terminating gateway type")
	addrs, err := getTermGatewayVirtualIPs(tx, idx, termGatewayConf.Services, &svc.EnterpriseMeta)
	if err != nil {
		return err
	}
	if svc.TaggedAddresses == nil {
		svc.TaggedAddresses = make(map[string]structs.ServiceAddress, len(addrs))
	}
	stdmaps.Copy(svc.TaggedAddresses, addrs)
	return nil
}

// writeServiceNodeTxn writes the row of a service instance. The node must
// exist. The store does not write a row that has no change. The row does not
// hold the node data. A read adds it.
func writeServiceNodeTxn(
	tx WriteTxn,
	idx uint64,
	node string,
	preserveIndexes bool,
	svc *structs.NodeService,
	stored *structs.ServiceNode,
) error {
	entry := svc.ToServiceNode(node)
	n, err := tx.First(tableNodes, indexID, Query{
		Value:          node,
		EnterpriseMeta: svc.EnterpriseMeta,
		PeerName:       svc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed node lookup: %w", err)
	}
	if n == nil {
		return ErrMissingNode
	}
	if stored != nil {
		entry.CreateIndex = stored.CreateIndex
		entry.ModifyIndex = stored.ModifyIndex
		if entry.IsSameService(stored) {
			return nil
		}
	}
	if !preserveIndexes {
		entry.ModifyIndex = idx
		if stored == nil {
			entry.CreateIndex = idx
		}
	}
	return catalogInsertService(tx, entry)
}

// assignServiceVirtualIP gives the virtual IP of a service. A service
// without a virtual IP gets a freed virtual IP, or the next virtual IP of the
// counter.
func assignServiceVirtualIP(tx WriteTxn, idx uint64, psn structs.PeeredServiceName) (string, error) {
	serviceVIP, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return "", fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	if serviceVIP != nil {
		return virtualIPString(asType[ServiceVirtualIP](serviceVIP).IP)
	}

	ip, err := takeFreeVirtualIPTxn(tx)
	if err != nil {
		return "", err
	}
	assignedVIP := ServiceVirtualIP{
		Service: psn,
		IP:      ip,
		RaftIndex: structs.RaftIndex{
			ModifyIndex: idx,
			CreateIndex: idx,
		},
	}
	if err := tx.Insert(tableServiceVirtualIPs, assignedVIP); err != nil {
		return "", fmt.Errorf("failed inserting service virtual IP entry: %w", err)
	}
	if err := updateVirtualIPMaxIndexes(tx, idx, psn.ServiceName.PartitionOrDefault(), psn.Peer); err != nil {
		return "", err
	}
	return virtualIPString(assignedVIP.IP)
}

// virtualIPString gives the address of a virtual IP offset.
func virtualIPString(offset net.IP) (string, error) {
	result, err := addIPOffset(startingVirtualIP(), offset)
	if err != nil {
		return "", err
	}
	return result.String(), nil
}

// takeFreeVirtualIPTxn gives the offset of a virtual IP that no service has.
// It takes a freed offset first. When no offset is free, it takes the next
// offset of the counter and writes the counter again.
func takeFreeVirtualIPTxn(tx WriteTxn) (net.IP, error) {
	latestVIP, err := tx.First(tableFreeVirtualIPs, indexCounterOnly, false)
	if err != nil {
		return nil, fmt.Errorf("failed virtual IP index lookup: %w", err)
	}
	if latestVIP == nil {
		latestVIP, err = tx.First(tableFreeVirtualIPs, indexCounterOnly, true)
		if err != nil {
			return nil, fmt.Errorf("failed virtual IP index lookup: %w", err)
		}
	}
	latest := FreeVirtualIP{IP: net.IPv4zero, IsCounter: true}
	if latestVIP != nil {
		if delErr := tx.Delete(tableFreeVirtualIPs, latestVIP); delErr != nil {
			return nil, fmt.Errorf("failed updating freed virtual IP table: %w", delErr)
		}
		latest = asType[FreeVirtualIP](latestVIP)
	}
	if !latest.IsCounter {
		return latest.IP, nil
	}

	next := FreeVirtualIP{IP: nextIP(latest.IP), IsCounter: true}
	if next.IP.Equal(virtualIPMaxOffset()) {
		return nil, errors.New("cannot allocate any more unique service virtual IPs")
	}
	if err := tx.Insert(tableFreeVirtualIPs, next); err != nil {
		return nil, fmt.Errorf("failed updating freed virtual IP table: %w", err)
	}
	return next.IP, nil
}

// nextIP gives a copy of ip plus one.
func nextIP(ip net.IP) net.IP {
	next := make(net.IP, len(ip))
	copy(next, ip)
	for i := len(next) - 1; i >= 0; i-- {
		next[i]++
		if next[i] != 0 {
			break
		}
	}
	return next
}

// AssignManualServiceVIPs gives a service the manual virtual IPs ips. It
// removes each of ips from the other services of the partition, because a
// manual virtual IP is unique in a partition. It tells if the service
// exists, and it gives the services that lost a manual virtual IP.
func (s *Store) AssignManualServiceVIPs(idx uint64, psn structs.PeeredServiceName, ips []string) (found bool, changed []structs.PeeredServiceName, err error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	modifiedEntries, err := removeManualIPsTxn(tx, idx, psn, ips)
	if err != nil {
		return false, nil, err
	}
	entry, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return false, nil, fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	if entry == nil {
		return false, nil, nil
	}

	newEntry := asType[ServiceVirtualIP](entry)
	// Do not write when nothing changes. Before, an update with the same
	// addresses increased the Raft indexes, and each query that waits on
	// them returned a new answer.
	if len(modifiedEntries) == 0 && sameIPSet(newEntry.ManualIPs, ips) {
		return true, nil, nil
	}
	newEntry.ManualIPs = ips
	newEntry.ModifyIndex = idx
	if err := tx.Insert(tableServiceVirtualIPs, newEntry); err != nil {
		return false, nil, fmt.Errorf("failed inserting service virtual IP entry: %w", err)
	}
	if err := updateVirtualIPMaxIndexes(tx, idx, psn.ServiceName.PartitionOrDefault(), psn.Peer); err != nil {
		return false, nil, err
	}
	if err := tx.Commit(); err != nil {
		return false, nil, err
	}
	return true, maps.SliceOfKeys(modifiedEntries), nil
}

// removeManualIPsTxn removes each of ips from the manual virtual IPs of the
// other services in the partition of psn. It gives the changed services.
func removeManualIPsTxn(
	tx WriteTxn,
	idx uint64,
	psn structs.PeeredServiceName,
	ips []string,
) (map[structs.PeeredServiceName]struct{}, error) {
	assignedIPs := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		assignedIPs[ip] = struct{}{}
	}
	modifiedEntries := make(map[structs.PeeredServiceName]struct{})
	for ip := range assignedIPs {
		entry, err := tx.First(tableServiceVirtualIPs, indexManualVIPs, psn.ServiceName.PartitionOrDefault(), ip)
		if err != nil {
			return nil, fmt.Errorf("failed service virtual IP lookup: %w", err)
		}
		if entry == nil {
			continue
		}
		other := asType[ServiceVirtualIP](entry)
		if other.Service.ServiceName.Matches(psn.ServiceName) {
			continue
		}
		var filteredIPs []string
		for _, existingIP := range other.ManualIPs {
			if _, ok := assignedIPs[existingIP]; !ok {
				filteredIPs = append(filteredIPs, existingIP)
			}
		}
		other.ManualIPs = filteredIPs
		other.ModifyIndex = idx
		if err := tx.Insert(tableServiceVirtualIPs, other); err != nil {
			return nil, fmt.Errorf("failed inserting service virtual IP entry: %w", err)
		}
		modifiedEntries[other.Service] = struct{}{}
	}
	return modifiedEntries, nil
}

// sameIPSet returns true when a and b have the same addresses. It ignores the
// order and repeated addresses.
func sameIPSet(a, b []string) bool {
	setA := make(map[string]struct{}, len(a))
	for _, ip := range a {
		setA[ip] = struct{}{}
	}
	setB := make(map[string]struct{}, len(b))
	for _, ip := range b {
		if _, ok := setA[ip]; !ok {
			return false
		}
		setB[ip] = struct{}{}
	}
	return len(setA) == len(setB)
}

// updateVirtualIPMaxIndexes sets the virtual IP index of a partition. For
// an imported service, it also sets the index of the imported virtual IPs.
func updateVirtualIPMaxIndexes(txn WriteTxn, idx uint64, partition, peerName string) error {
	if err := indexUpdateMaxTxn(txn, idx, partitionedIndexEntryName(tableServiceVirtualIPs, partition)); err != nil {
		return fmt.Errorf("failed while updating partitioned index: %w", err)
	}
	if peerName == "" {
		return nil
	}
	if err := indexUpdateMaxTxn(txn, idx, partitionedIndexEntryName(tableServiceVirtualIPs+".imported", partition)); err != nil {
		return fmt.Errorf("failed while updating partitioned index for imported services: %w", err)
	}
	return nil
}

// addIPOffset gives the IPv4 address a plus the offset b.
func addIPOffset(a, b net.IP) (net.IP, error) {
	a4 := a.To4()
	b4 := b.To4()
	if a4 == nil || b4 == nil {
		return nil, errors.New("ip is not ipv4")
	}
	var raw uint64
	for i := range 4 {
		raw = raw<<8 + uint64(a4[i]) + uint64(b4[i])
	}
	return net.IPv4(byte(raw>>24), byte(raw>>16), byte(raw>>8), byte(raw)), nil
}

// virtualIPsSupported tells if all servers support virtual IPs.
func virtualIPsSupported(tx ReadTxn, ws memdb.WatchSet) (bool, error) {
	return systemMetadataSet(tx, ws, structs.SystemMetadataVirtualIPsEnabled)
}

// terminatingGatewayVirtualIPsSupported tells if all servers support virtual
// IPs for the services of terminating gateways.
func terminatingGatewayVirtualIPsSupported(tx ReadTxn, ws memdb.WatchSet) (bool, error) {
	return systemMetadataSet(tx, ws, structs.SystemMetadataTermGatewayVirtualIPsEnabled)
}

// systemMetadataSet tells if a system metadata key has a value.
func systemMetadataSet(tx ReadTxn, ws memdb.WatchSet, key string) (bool, error) {
	_, entry, err := systemMetadataGetTxn(tx, ws, key)
	if err != nil {
		return false, fmt.Errorf("failed system metadata lookup: %w", err)
	}
	return entry != nil && entry.Value != "", nil
}

// Services gives each service instance of a partition and a peer, except the
// wildcard instances. With joinServiceNodes, each instance has its node data.
func (s *Store) Services(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string, joinServiceNodes bool) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := catalogServicesMaxIndex(tx, entMeta, peerName)
	services, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying services: %w", err)
	}
	ws.Add(services.WatchCh())

	var result structs.ServiceNodes
	for raw := services.Next(); raw != nil; raw = services.Next() {
		result = append(result, asType[*structs.ServiceNode](raw))
	}
	if !joinServiceNodes {
		return idx, result, nil
	}
	parsedResult, err := parseServiceNodes(tx, ws, result, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying and parsing services: %w", err)
	}
	return idx, parsedResult, nil
}

// ServiceList gives the name of each service of a partition and a peer.
func (s *Store) ServiceList(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceList, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return serviceListTxn(tx, ws, entMeta, peerName)
}

// serviceListTxn gives the name of each service of a partition and a peer.
func serviceListTxn(tx ReadTxn, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceList, error) {
	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)
	services, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying services: %w", err)
	}
	ws.Add(services.WatchCh())

	unique := make(map[structs.ServiceName]struct{})
	for raw := services.Next(); raw != nil; raw = services.Next() {
		unique[asType[*structs.ServiceNode](raw).CompoundServiceName().ServiceName] = struct{}{}
	}
	results := make(structs.ServiceList, 0, len(unique))
	for sn := range unique {
		results = append(results, structs.ServiceName{Name: sn.Name, EnterpriseMeta: sn.EnterpriseMeta})
	}
	return idx, results, nil
}

// ServicesByNodeMeta gives the service instances of each node with all of
// the metadata key and value pairs of filters. An empty filters map gives no
// instance.
func (s *Store) ServicesByNodeMeta(ws memdb.WatchSet, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, []*structs.ServiceNode, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := max(catalogServicesMaxIndex(tx, entMeta, peerName), catalogNodesMaxIndex(tx, entMeta, peerName))
	if len(filters) == 0 {
		return idx, nil, nil
	}

	// The index finds the nodes with one pair. The loop applies all pairs.
	firstKey := anyKey(filters)
	nodes, err := tx.Get(tableNodes, indexMeta, KeyValueQuery{
		Key:            firstKey,
		Value:          filters[firstKey],
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	ws.Add(nodes.WatchCh())

	// The watch set has a limit. The watch on all services replaces the
	// watches above the limit.
	allServices, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed services lookup: %w", err)
	}
	result, err := servicesOfNodes(tx, ws, nodes, filters, entMeta, allServices.WatchCh())
	if err != nil {
		return 0, nil, err
	}
	return idx, result, nil
}

// servicesOfNodes gives the service instances of each node of iter that
// satisfies filters.
func servicesOfNodes(
	tx ReadTxn,
	ws memdb.WatchSet,
	iter memdb.ResultIterator,
	filters map[string]string,
	entMeta *acl.EnterpriseMeta,
	allServicesCh <-chan struct{},
) (structs.ServiceNodes, error) {
	var result structs.ServiceNodes
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		n := asType[*structs.Node](raw)
		if len(filters) > 1 && !structs.SatisfiesMetaFilters(n.Meta, filters) {
			continue
		}
		services, err := catalogServiceListByNode(tx, n.Node, entMeta, n.PeerName, false)
		if err != nil {
			return nil, fmt.Errorf("failed querying services: %w", err)
		}
		ws.AddWithLimit(watchLimit, services.WatchCh(), allServicesCh)
		for svc := services.Next(); svc != nil; svc = services.Next() {
			result = append(result, asType[*structs.ServiceNode](svc))
		}
	}
	return result, nil
}

// maxIndexForService gives the raft index of a service. See
// serviceIndexOf.
func maxIndexForService(tx ReadTxn, serviceName string, serviceExists, checks bool, entMeta *acl.EnterpriseMeta, peerName string) uint64 {
	return serviceIndexOf(tx, serviceName, serviceExists, checks, entMeta, peerName).idx
}

// maxIndexAndWatchChForService gives the raft index of a service and its
// watch channel. See serviceIndexOf.
func maxIndexAndWatchChForService(tx ReadTxn, serviceName string, serviceExists, checks bool, entMeta *acl.EnterpriseMeta, peerName string) (idx uint64, ch <-chan struct{}) {
	si := serviceIndexOf(tx, serviceName, serviceExists, checks, entMeta, peerName)
	return si.idx, si.ch
}

// serviceIndex is the raft index of a service and the watch channel of that
// index. The channel can be nil.
type serviceIndex struct {
	idx uint64
	ch  <-chan struct{}
}

// serviceIndexOf gives the raft index of a service. For a service that does
// not exist, it gives the index of the last delete of the last instance of
// a service. Then a query that waits returns when the last instance goes
// away. It also returns when an instance registers or another service goes
// away.
//
// The result has a watch channel only when the service exists and has an
// index. Then a query can watch only this channel in the usual case.
func serviceIndexOf(tx ReadTxn, serviceName string, serviceExists, checks bool, entMeta *acl.EnterpriseMeta, peerName string) serviceIndex {
	if !serviceExists {
		res, err := catalogServiceLastExtinctionIndex(tx, entMeta, peerName)
		if missingIdx, ok := res.(*IndexEntry); ok && err == nil {
			// This index does not change when an instance registers, so
			// the result has no watch channel.
			return serviceIndex{idx: missingIdx.Value}
		}
	}
	ch, res, err := catalogServiceMaxIndex(tx, serviceName, entMeta, peerName)
	if idx, ok := res.(*IndexEntry); ok && err == nil {
		return serviceIndex{idx: idx.Value, ch: ch}
	}
	return serviceIndex{idx: catalogMaxIndex(tx, entMeta, peerName, checks)}
}

// maxIndexAndWatchChsForServiceNodes gives the largest raft index and the
// watch channels of the services of nodes.
func maxIndexAndWatchChsForServiceNodes(tx ReadTxn, nodes structs.ServiceNodes, watchChecks bool) (maxIdx uint64, watchChans []<-chan struct{}) {
	seen := make(map[structs.ServiceName]bool)
	for _, node := range nodes {
		sn := structs.NewServiceName(node.ServiceName, &node.EnterpriseMeta)
		if seen[sn] {
			continue
		}
		seen[sn] = true
		idx, svcCh := maxIndexAndWatchChForService(tx, sn.Name, true, watchChecks, &sn.EnterpriseMeta, node.PeerName)
		maxIdx = max(maxIdx, idx)
		if svcCh != nil {
			watchChans = append(watchChans, svcCh)
		}
	}
	return maxIdx, watchChans
}

// ConnectServiceNodes gives the connect proxies and the connect native
// instances of a service, and the terminating gateways that link to it.
func (s *Store) ConnectServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          serviceName,
		PeerName:       peerName,
		EnterpriseMeta: *entMeta,
	}
	return serviceNodesTxn(tx, ws, indexConnect, q)
}

// ServiceNodes gives the instances of a service.
func (s *Store) ServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          serviceName,
		PeerName:       peerName,
		EnterpriseMeta: *entMeta,
	}
	return serviceNodesTxn(tx, ws, indexService, q)
}

// serviceNodesTxn gives the instances of the service of q from an index of
// the services table, with their node data. The connect index also gives
// the terminating gateways that link to the service. The gateways add to
// the proxies, so that a service can move to the mesh one instance at a
// time.
func serviceNodesTxn(tx ReadTxn, ws memdb.WatchSet, index string, q Query) (uint64, structs.ServiceNodes, error) {
	services, err := tx.Get(tableServices, index, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	ws.Add(services.WatchCh())

	var results structs.ServiceNodes
	for raw := services.Next(); raw != nil; raw = services.Next() {
		results = append(results, asType[*structs.ServiceNode](raw))
	}

	var idx uint64
	if index == indexConnect && q.PeerName == "" {
		gwIdx, gateways, gwErr := terminatingGatewaysOfTxn(tx, ws, q)
		if gwErr != nil {
			return 0, nil, gwErr
		}
		idx = gwIdx
		results = append(results, gateways...)
	}

	results, err = parseServiceNodes(tx, ws, results, &q.EnterpriseMeta, q.PeerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %w", err)
	}
	svcIdx := maxIndexForService(tx, q.Value, len(results) > 0, false, &q.EnterpriseMeta, q.PeerName)
	return max(idx, svcIdx), results, nil
}

// terminatingGatewaysOfTxn gives the instances of the terminating gateways
// that link to the service of q. It watches the gateway services.
func terminatingGatewaysOfTxn(tx ReadTxn, ws memdb.WatchSet, q Query) (uint64, structs.ServiceNodes, error) {
	gwIdx, nodes, err := serviceGatewayNodes(tx, ws, q.Value, structs.ServiceKindTerminatingGateway, &q.EnterpriseMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway nodes lookup: %w", err)
	}
	svcIdx, chans := maxIndexAndWatchChsForServiceNodes(tx, nodes, false)
	for _, ch := range chans {
		ws.Add(ch)
	}
	return max(gwIdx, svcIdx), nodes, nil
}

// ServiceTagNodes gives the instances of a service that have all of tags.
func (s *Store) ServiceTagNodes(ws memdb.WatchSet, service string, tags []string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	services, err := tx.Get(tableServices, indexService, Query{
		Value:          service,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	ws.Add(services.WatchCh())

	serviceExists := false
	var results structs.ServiceNodes
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw)
		serviceExists = true
		if !serviceTagsFilter(svc, tags) {
			results = append(results, svc)
		}
	}
	results, err = parseServiceNodes(tx, ws, results, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %w", err)
	}
	return maxIndexForService(tx, service, serviceExists, false, entMeta, peerName), results, nil
}

// serviceTagFilter returns true (filter the instance) when the instance does
// not have tag. The match ignores the case.
func serviceTagFilter(sn *structs.ServiceNode, tag string) bool {
	for _, t := range sn.ServiceTags {
		if strings.EqualFold(t, tag) {
			return false
		}
	}
	return true
}

// serviceTagsFilter returns true (filter the instance) when the instance does
// not have one or more of tags.
func serviceTagsFilter(sn *structs.ServiceNode, tags []string) bool {
	for _, tag := range tags {
		if serviceTagFilter(sn, tag) {
			return true
		}
	}
	return false
}

// ServiceAddressNodes gives the service instances that have address as their
// address or as a tagged address. The raft index is the index of the
// services. Before, the index was 0, so a query that waited did not see a
// change.
func (s *Store) ServiceAddressNodes(ws memdb.WatchSet, address string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)
	services, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	ws.Add(services.WatchCh())

	var results structs.ServiceNodes
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw)
		if serviceHasAddress(svc, address) {
			results = append(results, svc)
		}
	}
	results, err = parseServiceNodes(tx, ws, results, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %w", err)
	}
	return idx, results, nil
}

// serviceHasAddress tells if an instance has address as its address or as a
// tagged address.
func serviceHasAddress(svc *structs.ServiceNode, address string) bool {
	if svc.ServiceAddress == address {
		return true
	}
	for _, addr := range svc.ServiceTaggedAddresses {
		if addr.Address == address {
			return true
		}
	}
	return false
}

// parseServiceNodes gives a copy of each instance with the data of its node.
// The copy keeps the rows of the store unchanged.
func parseServiceNodes(tx ReadTxn, ws memdb.WatchSet, services structs.ServiceNodes, entMeta *acl.EnterpriseMeta, peerName string) (structs.ServiceNodes, error) {
	// The watch set has a limit. The watch on all nodes replaces the
	// watches above the limit.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	allNodesCh := allNodes.WatchCh()

	results := make(structs.ServiceNodes, 0, len(services))
	for _, sn := range services {
		watchCh, n, nodeErr := tx.FirstWatch(tableNodes, indexID, Query{
			Value:          sn.Node,
			EnterpriseMeta: sn.EnterpriseMeta,
			PeerName:       sn.PeerName,
		})
		if nodeErr != nil {
			return nil, fmt.Errorf("failed node lookup: %w", nodeErr)
		}
		ws.AddWithLimit(watchLimit, watchCh, allNodesCh)

		// An agent can use the tagged addresses to translate addresses.
		node := asType[*structs.Node](n)
		s := sn.PartialClone()
		s.ID = node.ID
		s.Address = node.Address
		s.Datacenter = node.Datacenter
		s.TaggedAddresses = node.TaggedAddresses
		s.Merge(node.GetEnterpriseMeta())
		s.NodeMeta = node.Meta
		results = append(results, s)
	}
	if len(results) == 0 {
		return nil, nil
	}
	return results, nil
}

// NodeService gives a service instance of a node.
func (s *Store) NodeService(ws memdb.WatchSet, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeService, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := catalogServicesMaxIndex(tx, entMeta, peerName)
	service, err := getNodeServiceTxn(tx, ws, nodeName, serviceID, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying service for node %q: %w", nodeName, err)
	}
	return idx, service, nil
}

// getNodeServiceTxn gives a service instance of a node, or nil.
func getNodeServiceTxn(tx ReadTxn, ws memdb.WatchSet, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.NodeService, error) {
	sn, err := getServiceNodeTxn(tx, ws, nodeName, serviceID, entMeta, peerName)
	if err != nil || sn == nil {
		return nil, err
	}
	return sn.ToNodeService(), nil
}

// getServiceNodeTxn gives the row of a service instance of a node, or nil.
func getServiceNodeTxn(tx ReadTxn, ws memdb.WatchSet, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.ServiceNode, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	watch, service, err := tx.FirstWatch(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: *entMeta,
		Node:           nodeName,
		Service:        serviceID,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, fmt.Errorf("failed querying service for node %q: %w", nodeName, err)
	}
	ws.Add(watch)
	if service == nil {
		return nil, nil
	}
	return asType[*structs.ServiceNode](service), nil
}

// ServiceNode gives a service instance of the node with an ID or a name. The
// ID of the result is the ID of the node.
func (s *Store) ServiceNode(nodeID, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.ServiceNode, error) {
	node, err := s.nodeByIDOrName(nodeID, nodeName, entMeta, peerName)
	if err != nil {
		return 0, nil, err
	}

	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := catalogServicesMaxIndex(tx, entMeta, peerName)
	service, err := getServiceNodeTxn(tx, nil, node.Node, serviceID, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying service for node %q: %w", node.Node, err)
	}
	if service != nil {
		service.ID = node.ID
	}
	return idx, service, nil
}

// ErrNodeIDOrNameRequired tells that a lookup of a service instance has no
// node ID and no node name.
// semscope: allow(NASA-P10-06) a sentinel error.
var ErrNodeIDOrNameRequired = errors.New("node ID or name required to lookup the service")

// nodeByIDOrName gives the node with nodeID, or with nodeName when nodeID is
// empty. It gives ErrNodeNotFound when the node does not exist.
func (s *Store) nodeByIDOrName(nodeID, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.Node, error) {
	var (
		node *structs.Node
		err  error
	)
	switch {
	case nodeID != "":
		if _, node, err = s.GetNodeID(types.NodeID(nodeID), entMeta, peerName); err != nil {
			return nil, fmt.Errorf("failure looking up node by ID %s: %w", nodeID, err)
		}
	case nodeName != "":
		if _, node, err = s.GetNode(nodeName, entMeta, peerName); err != nil {
			return nil, fmt.Errorf("failure looking up node by name %s: %w", nodeName, err)
		}
	default:
		return nil, ErrNodeIDOrNameRequired
	}
	if node == nil {
		return nil, ErrNodeNotFound
	}
	return node, nil
}

// nodeServices finds a node by its name, or by a unique prefix of its ID. It
// gives the raft index of the node and an iterator over its services. done
// is true when no node matches, or when more than one node matches the ID
// prefix.
func (s *Store) nodeServices(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string, allowWildcard bool) (
	done bool,
	idx uint64,
	node *structs.Node,
	services memdb.ResultIterator,
	err error,
) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	node, idx, err = lookupNodeByNameOrIDTxn(tx, ws, nodeNameOrID, entMeta, peerName)
	if err != nil || node == nil {
		return true, idx, nil, nil, err
	}

	services, err = catalogServiceListByNode(tx, node.Node, entMeta, peerName, allowWildcard)
	if err != nil {
		return true, 0, nil, nil, fmt.Errorf("failed querying services for node %q: %w", node.Node, err)
	}
	ws.Add(services.WatchCh())
	return false, catalogNodeMaxIndex(tx, node.Node, entMeta, peerName), node, services, nil
}

// lookupNodeByNameOrIDTxn finds a node by its name, or by a unique prefix of
// its ID. When no node matches, it gives nil and the index of the last node
// delete. When more than one node matches the ID prefix, it gives nil and
// index 0.
func lookupNodeByNameOrIDTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	nodeNameOrID string,
	entMeta *acl.EnterpriseMeta,
	peerName string,
) (*structs.Node, uint64, error) {
	watchCh, n, err := tx.FirstWatch(tableNodes, indexID, Query{
		Value:          nodeNameOrID,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("node lookup failed: %w", err)
	}
	if n != nil {
		ws.Add(watchCh)
		return asType[*structs.Node](n), 0, nil
	}
	if len(nodeNameOrID) < minUUIDLookupLen {
		ws.Add(watchCh)
		return nil, 0, nil
	}

	iter, err := tx.Get(tableNodes, indexUUID+"_prefix", Query{
		Value:          resizeNodeLookupKey(nodeNameOrID),
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	// The index gives an error for a key that is not hex. Then the key is
	// not an ID prefix, and no node matches.
	if err == nil {
		n = iter.Next()
	}
	if n == nil {
		// No node matches. Watch the node name.
		ws.Add(watchCh)
		return nil, catalogNodeLastExtinctionIndex(tx, entMeta, peerName), nil
	}
	idWatchCh := iter.WatchCh()
	if iter.Next() != nil {
		// A node lookup cannot be ambiguous. Watch the node name.
		ws.Add(watchCh)
		return nil, 0, nil
	}
	ws.Add(idWatchCh)
	return asType[*structs.Node](n), 0, nil
}

// NodeServices gives the service instances of a node with a name or an ID,
// in a map of service IDs.
func (s *Store) NodeServices(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeServices, error) {
	done, idx, node, services, err := s.nodeServices(ws, nodeNameOrID, entMeta, peerName, false)
	if done || err != nil {
		return idx, nil, err
	}
	ns := &structs.NodeServices{
		Node:     node,
		Services: make(map[string]*structs.NodeService),
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw).ToNodeService()
		ns.Services[svc.ID] = svc
	}
	return idx, ns, nil
}

// NodeServiceList gives the service instances of a node with a name or an
// ID, in a list.
func (s *Store) NodeServiceList(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeServiceList, error) {
	done, idx, node, services, err := s.nodeServices(ws, nodeNameOrID, entMeta, peerName, true)
	if done || err != nil {
		return idx, nil, err
	}
	if idx == 0 {
		return 0, nil, nil
	}
	ns := &structs.NodeServiceList{
		Node: node,
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		ns.Services = append(ns.Services, asType[*structs.ServiceNode](raw).ToNodeService())
	}
	return idx, ns, nil
}

// DeleteService deletes a service instance of a node with its checks.
func (s *Store) DeleteService(idx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.deleteServiceTxn(tx, idx, nodeName, serviceID, entMeta, peerName); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteServiceCASTxn deletes a service instance only when its last write
// index is cidx. It tells if the delete occurred.
func (s *Store) deleteServiceCASTxn(tx WriteTxn, idx, cidx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (bool, error) {
	service, err := getNodeServiceTxn(tx, nil, nodeName, serviceID, entMeta, peerName)
	if err != nil {
		return false, fmt.Errorf("service lookup failed: %w", err)
	}
	if service == nil || service.ModifyIndex != cidx {
		return false, nil
	}
	if err := s.deleteServiceTxn(tx, idx, nodeName, serviceID, entMeta, peerName); err != nil {
		return false, err
	}
	return true, nil
}

// deleteServiceTxn deletes a service instance of a node in tx, with its
// checks. When the last instance of the service goes away, it also frees the
// virtual IP and deletes the service name rows. It updates the gateway links
// of the service.
func (s *Store) deleteServiceTxn(tx WriteTxn, idx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	nsq := NodeServiceQuery{
		EnterpriseMeta: *entMeta,
		Node:           nodeName,
		Service:        serviceID,
		PeerName:       peerName,
	}
	service, err := tx.First(tableServices, indexID, nsq)
	if err != nil {
		return fmt.Errorf("failed service lookup: %w", err)
	}
	if service == nil {
		return nil
	}
	if err := s.deleteServiceChecksTxn(tx, idx, &nsq); err != nil {
		return err
	}
	if err := catalogUpdateCheckIndexes(tx, idx, entMeta, peerName); err != nil {
		return err
	}
	svc := asType[*structs.ServiceNode](service)
	if err := deleteServiceRowTxn(tx, idx, nodeName, entMeta, svc); err != nil {
		return err
	}
	if err := updateServiceNameAfterDeleteTxn(tx, idx, entMeta, svc); err != nil {
		return err
	}
	if svc.PeerName != "" {
		return nil
	}
	if err := cleanupConnectEnabledTxn(tx, idx, svc); err != nil {
		return err
	}
	sn := structs.ServiceName{Name: svc.ServiceName, EnterpriseMeta: svc.EnterpriseMeta}
	if err := cleanupGatewayWildcards(tx, idx, sn, false); err != nil {
		return fmt.Errorf("failed to clean up gateway-service associations for %q: %w", sn.String(), err)
	}
	return nil
}

// deleteServiceChecksTxn deletes each check of the service instance of nsq.
// The delete of a check also deletes the sessions of the check.
func (s *Store) deleteServiceChecksTxn(tx WriteTxn, idx uint64, nsq *NodeServiceQuery) error {
	checks, err := tx.Get(tableChecks, indexNodeService, *nsq)
	if err != nil {
		return fmt.Errorf("failed service check lookup: %w", err)
	}
	var deleteChecks []*structs.HealthCheck
	for raw := checks.Next(); raw != nil; raw = checks.Next() {
		deleteChecks = append(deleteChecks, asType[*structs.HealthCheck](raw))
	}
	// Delete after the loop, because a delete changes the iterator.
	for _, check := range deleteChecks {
		if err := s.deleteCheckTxn(tx, idx, nsq.Node, check.CheckID, &check.EnterpriseMeta, check.PeerName); err != nil {
			return err
		}
	}
	return nil
}

// deleteServiceRowTxn deletes the row of a service instance and sets the
// service and node indexes. The node indexes change, because a node query
// gives the services of the node.
func deleteServiceRowTxn(tx WriteTxn, idx uint64, nodeName string, entMeta *acl.EnterpriseMeta, svc *structs.ServiceNode) error {
	if err := tx.Delete(tableServices, svc); err != nil {
		return fmt.Errorf("failed deleting service: %w", err)
	}
	if err := catalogUpdateServicesIndexes(tx, idx, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating services indexes: %w", err)
	}
	if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating service-kind indexes: %w", err)
	}
	if err := catalogUpdateNodesIndexes(tx, idx, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating nodes indexes: %w", err)
	}
	if err := catalogUpdateNodeIndexes(tx, idx, nodeName, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating node indexes: %w", err)
	}
	return nil
}

// updateServiceNameAfterDeleteTxn sets the index of the service of a deleted
// instance. When no instance of the service stays, it does these steps: It
// deletes the index of the service. It sets the index of the last delete. It
// frees the virtual IP. For a local service, it deletes the service name row.
func updateServiceNameAfterDeleteTxn(tx WriteTxn, idx uint64, entMeta *acl.EnterpriseMeta, svc *structs.ServiceNode) error {
	q := Query{
		Value:          svc.ServiceName,
		EnterpriseMeta: *entMeta,
		PeerName:       svc.PeerName,
	}
	remainingService, err := tx.First(tableServices, indexService, q)
	if err != nil {
		return fmt.Errorf("could not find any service %s: %w", svc.ServiceName, err)
	}
	if remainingService != nil {
		return catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, entMeta, svc.PeerName)
	}

	_, serviceIndex, err := catalogServiceMaxIndex(tx, svc.ServiceName, entMeta, svc.PeerName)
	if err == nil && serviceIndex != nil {
		if delErr := tx.Delete(tableIndex, serviceIndex); delErr != nil {
			return fmt.Errorf("failed deleting serviceIndex %s: %w", svc.ServiceName, delErr)
		}
	}
	if err := catalogUpdateServiceExtinctionIndex(tx, idx, entMeta, svc.PeerName); err != nil {
		return err
	}
	psn := svc.CompoundServiceName()
	if err := freeServiceVirtualIP(tx, idx, psn, nil); err != nil {
		return fmt.Errorf("failed to clean up virtual IP for %q: %w", psn.String(), err)
	}
	if svc.PeerName != "" {
		return nil
	}
	if err := cleanupKindServiceName(tx, idx, psn.ServiceName, svc.ServiceKind); err != nil {
		return fmt.Errorf("failed to persist service name: %w", err)
	}
	return nil
}

// cleanupConnectEnabledTxn runs after the delete of a proxy or a connect
// native instance. When the service has no connect instance now, it deletes
// the connect-enabled service name row. It also updates the gateway links of
// that service, because the names of a proxy and its service can differ.
func cleanupConnectEnabledTxn(tx WriteTxn, idx uint64, svc *structs.ServiceNode) error {
	if svc.ServiceKind != structs.ServiceKindConnectProxy && !svc.ServiceConnect.Native {
		return nil
	}
	service := svc.ServiceName
	if svc.ServiceKind == structs.ServiceKindConnectProxy {
		service = svc.ServiceProxy.DestinationServiceName
	}
	sn := structs.ServiceName{Name: service, EnterpriseMeta: svc.EnterpriseMeta}
	connectEnabled, err := serviceHasConnectEnabledInstances(tx, sn.Name, &sn.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed to search for connect instances for service %q: %w", sn.Name, err)
	}
	if connectEnabled {
		return nil
	}
	if err := cleanupKindServiceName(tx, idx, sn, structs.ServiceKindConnectEnabled); err != nil {
		return fmt.Errorf("failed to cleanup connect-enabled service name: %w", err)
	}
	if err := cleanupGatewayWildcards(tx, idx, sn, false); err != nil {
		return fmt.Errorf("failed to clean up gateway-service associations for %q: %w", sn.String(), err)
	}
	return nil
}

// freeServiceVirtualIP frees the virtual IP of a service when nothing uses
// it now. An instance of the service, a config entry of the service, or a
// terminating gateway other than excludeGateway uses it.
func freeServiceVirtualIP(
	tx WriteTxn,
	idx uint64,
	psn structs.PeeredServiceName,
	excludeGateway *structs.ServiceName,
) error {
	supported, err := virtualIPsSupported(tx, nil)
	if err != nil || !supported {
		return err
	}
	used, err := virtualIPInUse(tx, psn, excludeGateway)
	if err != nil || used {
		return err
	}
	serviceVIP, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	if serviceVIP == nil {
		return nil
	}
	if err := tx.Delete(tableServiceVirtualIPs, serviceVIP); err != nil {
		return fmt.Errorf("failed updating freed virtual IP table: %w", err)
	}
	freed := FreeVirtualIP{IP: asType[ServiceVirtualIP](serviceVIP).IP}
	if err := tx.Insert(tableFreeVirtualIPs, freed); err != nil {
		return fmt.Errorf("failed updating freed virtual IP table: %w", err)
	}
	return updateVirtualIPMaxIndexes(tx, idx, psn.ServiceName.PartitionOrDefault(), psn.Peer)
}

// virtualIPInUse tells if an instance, a config entry or a terminating
// gateway other than excludeGateway still uses the virtual IP of psn.
func virtualIPInUse(tx ReadTxn, psn structs.PeeredServiceName, excludeGateway *structs.ServiceName) (bool, error) {
	q := Query{
		Value:          psn.ServiceName.Name,
		EnterpriseMeta: psn.ServiceName.EnterpriseMeta,
		PeerName:       psn.Peer,
	}
	remainingService, err := tx.First(tableServices, indexService, q)
	if err != nil {
		return false, fmt.Errorf("failed service lookup for %q: %w", psn.ServiceName.Name, err)
	}
	if remainingService != nil {
		return true, nil
	}
	configEntryVIPKinds := []string{
		structs.ServiceResolver,
		structs.ServiceRouter,
		structs.ServiceSplitter,
		structs.ServiceDefaults,
		structs.ServiceIntentions,
	}
	for _, kind := range configEntryVIPKinds {
		_, entry, entryErr := configEntryTxn(tx, nil, kind, psn.ServiceName.Name, &psn.ServiceName.EnterpriseMeta)
		if entryErr != nil {
			return false, fmt.Errorf("failed config entry lookup for %s/%s: %w", kind, psn.ServiceName.Name, entryErr)
		}
		if entry != nil {
			return true, nil
		}
	}
	return termGatewayLinksService(tx, psn.ServiceName, excludeGateway)
}

// termGatewayLinksService tells if a terminating gateway other than
// excludeGateway links to sn. It is false when the servers do not support
// virtual IPs for terminating gateways.
func termGatewayLinksService(tx ReadTxn, sn structs.ServiceName, excludeGateway *structs.ServiceName) (bool, error) {
	supported, err := terminatingGatewayVirtualIPsSupported(tx, nil)
	if err != nil || !supported {
		return false, err
	}
	links, err := gatewayLinksOf(tx, sn)
	if err != nil {
		return false, err
	}
	for _, link := range links {
		if link.GatewayKind != structs.ServiceKindTerminatingGateway {
			continue
		}
		if excludeGateway == nil || !link.Gateway.Matches(*excludeGateway) {
			return true, nil
		}
	}
	return false, nil
}

// EnsureCheck writes a health check.
func (s *Store) EnsureCheck(idx uint64, hc *structs.HealthCheck) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.ensureCheckTxn(tx, idx, false, hc); err != nil {
		return err
	}
	return tx.Commit()
}

// updateAllServiceIndexesOfNode sets the raft index of each service of a
// node to idx.
func updateAllServiceIndexesOfNode(tx WriteTxn, idx uint64, nodeID string, entMeta *acl.EnterpriseMeta, peerName string) error {
	if peerName == "" {
		peerName = structs.LocalPeerKeyword
	}
	services, err := tx.Get(tableServices, indexNode, Query{
		Value:          nodeID,
		EnterpriseMeta: *entMeta.WithWildcardNamespace(),
		PeerName:       peerName,
	})
	if err != nil {
		return fmt.Errorf("failed updating services for node %s: %w", nodeID, err)
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc := asType[*structs.ServiceNode](raw)
		if err := catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
		if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
	}
	return nil
}

// ensureCheckCASTxn writes a check only when the CAS index of hc matches the
// stored check. A CAS index of 0 writes the check only when it does not
// exist. It tells if the write occurred.
func (s *Store) ensureCheckCASTxn(tx WriteTxn, idx uint64, hc *structs.HealthCheck) (bool, error) {
	_, existing, err := getNodeCheckTxn(tx, hc.Node, hc.CheckID, &hc.EnterpriseMeta, hc.PeerName)
	if err != nil {
		return false, fmt.Errorf("failed health check lookup: %w", err)
	}
	var storedIndex uint64
	if existing != nil {
		storedIndex = existing.ModifyIndex
	}
	if (existing == nil) != (hc.ModifyIndex == 0) || hc.ModifyIndex != storedIndex {
		return false, nil
	}
	if err := s.ensureCheckTxn(tx, idx, false, hc); err != nil {
		return false, err
	}
	return true, nil
}

// ensureCheckTxn writes a health check in tx. The node of the check must
// exist, and the service of a service check must exist. A critical check
// deletes the sessions that use it.
func (s *Store) ensureCheckTxn(tx WriteTxn, idx uint64, preserveIndexes bool, hc *structs.HealthCheck) error {
	existing, err := tx.First(tableChecks, indexID, NodeCheckQuery{
		EnterpriseMeta: hc.EnterpriseMeta,
		Node:           hc.Node,
		CheckID:        string(hc.CheckID),
		PeerName:       hc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed health check lookup: %w", err)
	}
	var stored *structs.HealthCheck
	if existing != nil {
		stored = asType[*structs.HealthCheck](existing)
		hc.CreateIndex = stored.CreateIndex
		hc.ModifyIndex = stored.ModifyIndex
	} else if !preserveIndexes {
		hc.CreateIndex = idx
	}
	if hc.Status == "" {
		hc.Status = api.HealthCritical
	}

	node, err := tx.First(tableNodes, indexID, Query{
		Value:          hc.Node,
		EnterpriseMeta: hc.EnterpriseMeta,
		PeerName:       hc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed node lookup: %w", err)
	}
	if node == nil {
		return ErrMissingNode
	}
	modified, err := updateCheckTargetIndexesTxn(tx, idx, hc, stored)
	if err != nil {
		return err
	}
	if hc.Status == api.HealthCritical && hc.PeerName == "" {
		if sessErr := s.deleteCheckSessionsTxn(tx, idx, hc); sessErr != nil {
			return sessErr
		}
	}
	if !modified {
		return nil
	}
	if !preserveIndexes {
		hc.ModifyIndex = idx
	}
	return catalogInsertCheck(tx, hc, idx)
}

// updateCheckTargetIndexesTxn copies the service name and tags to a service
// check, and tells if the check changes. For a changed check, it sets the
// indexes of the service of the check. A node check changes each service of
// the node.
func updateCheckTargetIndexesTxn(tx WriteTxn, idx uint64, hc, stored *structs.HealthCheck) (bool, error) {
	if hc.ServiceID == "" {
		if stored != nil && stored.IsSame(hc) {
			return false, nil
		}
		return true, updateAllServiceIndexesOfNode(tx, idx, hc.Node, &hc.EnterpriseMeta, hc.PeerName)
	}

	service, err := tx.First(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: hc.EnterpriseMeta,
		Node:           hc.Node,
		Service:        hc.ServiceID,
		PeerName:       hc.PeerName,
	})
	if err != nil {
		return false, fmt.Errorf("failed service lookup: %w", err)
	}
	if service == nil {
		return false, ErrMissingService
	}
	svc := asType[*structs.ServiceNode](service)
	hc.ServiceName = svc.ServiceName
	hc.ServiceTags = svc.ServiceTags
	if stored != nil && stored.IsSame(hc) {
		return false, nil
	}
	if err := catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return false, err
	}
	if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return false, err
	}
	return true, nil
}

// deleteCheckSessionsTxn deletes each session that uses a check.
func (s *Store) deleteCheckSessionsTxn(tx WriteTxn, idx uint64, hc *structs.HealthCheck) error {
	sessions, err := checkSessionsTxn(tx, hc)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		if err := s.deleteSessionTxn(tx, idx, sess.Session, &sess.EnterpriseMeta); err != nil {
			return fmt.Errorf("failed deleting session: %w", err)
		}
	}
	return nil
}

// NodeCheck gives a health check of a node.
func (s *Store) NodeCheck(nodeName string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.HealthCheck, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return getNodeCheckTxn(tx, nodeName, checkID, entMeta, peerName)
}

// getNodeCheckTxn gives a health check of a node, or nil, with the index of
// the checks.
func getNodeCheckTxn(tx ReadTxn, nodeName string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.HealthCheck, error) {
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	check, err := tx.First(tableChecks, indexID,
		NodeCheckQuery{
			EnterpriseMeta: *entMeta,
			Node:           nodeName,
			CheckID:        string(checkID),
			PeerName:       peerName,
		})
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %w", err)
	}
	if check == nil {
		return idx, nil, nil
	}
	return idx, asType[*structs.HealthCheck](check), nil
}

// NodeChecks gives the health checks of a node.
func (s *Store) NodeChecks(ws memdb.WatchSet, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)
	iter, err := catalogListChecksByNode(tx, Query{
		Value:          nodeName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	return idx, collectChecks(iter), nil
}

// collectChecks gives each health check of iter.
func collectChecks(iter memdb.ResultIterator) structs.HealthChecks {
	var results structs.HealthChecks
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		results = append(results, asType[*structs.HealthCheck](raw))
	}
	return results
}

// ServiceChecks gives the health checks of each instance of a service name.
func (s *Store) ServiceChecks(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := catalogChecksMaxIndex(tx, entMeta, peerName)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          serviceName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	iter, err := tx.Get(tableChecks, indexService, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	return idx, collectChecks(iter), nil
}

// ServiceChecksByNodeMeta gives the health checks of each instance of a
// service name on a node with all of the metadata pairs of filters.
func (s *Store) ServiceChecksByNodeMeta(ws memdb.WatchSet, serviceName string, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx := maxIndexForService(tx, serviceName, true, true, entMeta, peerName)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          serviceName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	iter, err := tx.Get(tableChecks, indexService, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	return parseChecksByNodeMeta(tx, ws, idx, iter, filters, entMeta, peerName)
}

// ChecksInState gives the health checks with a status. The status
// api.HealthAny gives all checks.
func (s *Store) ChecksInState(ws memdb.WatchSet, state string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx, iter, err := checksInStateTxn(tx, ws, state, entMeta, peerName)
	if err != nil {
		return 0, nil, err
	}
	return idx, collectChecks(iter), nil
}

// ChecksInStateByNodeMeta gives the health checks with a status on a node
// with all of the metadata pairs of filters.
func (s *Store) ChecksInStateByNodeMeta(ws memdb.WatchSet, state string, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx, iter, err := checksInStateTxn(tx, ws, state, entMeta, peerName)
	if err != nil {
		return 0, nil, err
	}
	return parseChecksByNodeMeta(tx, ws, idx, iter, filters, entMeta, peerName)
}

// checksInStateTxn gives an iterator over the health checks with a status.
// The status api.HealthAny gives all checks.
func checksInStateTxn(tx ReadTxn, ws memdb.WatchSet, state string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, memdb.ResultIterator, error) {
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	index := indexID + "_prefix"
	if state != api.HealthAny {
		q.Value = state
		index = indexStatus
	}
	iter, err := tx.Get(tableChecks, index, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	return idx, iter, nil
}

// parseChecksByNodeMeta gives the health checks of iter on a node with all
// of the metadata pairs of filters.
func parseChecksByNodeMeta(
	tx ReadTxn,
	ws memdb.WatchSet,
	idx uint64,
	iter memdb.ResultIterator,
	filters map[string]string,
	entMeta *acl.EnterpriseMeta,
	peerName string,
) (uint64, structs.HealthChecks, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	// The watch set has a limit. The watch on all nodes replaces the
	// watches above the limit.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	allNodesCh := allNodes.WatchCh()

	var results structs.HealthChecks
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		healthCheck := asType[*structs.HealthCheck](raw)
		watchCh, node, nodeErr := tx.FirstWatch(tableNodes, indexID, Query{
			Value:          healthCheck.Node,
			EnterpriseMeta: healthCheck.EnterpriseMeta,
			PeerName:       healthCheck.PeerName,
		})
		if nodeErr != nil {
			return 0, nil, fmt.Errorf("failed node lookup: %w", nodeErr)
		}
		if node == nil {
			return 0, nil, ErrMissingNode
		}
		// Watch the nodes that the filters remove too. Then a change of
		// their metadata wakes the query.
		ws.AddWithLimit(watchLimit, watchCh, allNodesCh)
		if structs.SatisfiesMetaFilters(asType[*structs.Node](node).Meta, filters) {
			results = append(results, healthCheck)
		}
	}
	return idx, results, nil
}

// DeleteCheck deletes a health check.
func (s *Store) DeleteCheck(idx uint64, node string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.deleteCheckTxn(tx, idx, node, checkID, entMeta, peerName); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteCheckCASTxn deletes a health check only when its last write index
// is cidx. It tells if the delete occurred.
func (s *Store) deleteCheckCASTxn(
	tx WriteTxn,
	idx, cidx uint64,
	node string,
	checkID types.CheckID,
	entMeta *acl.EnterpriseMeta,
	peerName string,
) (bool, error) {
	_, hc, err := getNodeCheckTxn(tx, node, checkID, entMeta, peerName)
	if err != nil {
		return false, fmt.Errorf("check lookup failed: %w", err)
	}
	if hc == nil || hc.ModifyIndex != cidx {
		return false, nil
	}
	if err := s.deleteCheckTxn(tx, idx, node, checkID, entMeta, peerName); err != nil {
		return false, err
	}
	return true, nil
}

// NodeServiceQuery is a query for the node and service index of the checks
// table.
type NodeServiceQuery struct {
	Node     string
	Service  string
	PeerName string
	acl.EnterpriseMeta
}

// PeerOrEmpty gives the peer name of the query.
func (q NodeServiceQuery) PeerOrEmpty() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.PeerName
}

// NamespaceOrDefault gives the namespace of the query. The method exists
// because the method of acl.EnterpriseMeta has a pointer receiver.
func (q NodeServiceQuery) NamespaceOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition of the query. The method exists
// because the method of acl.EnterpriseMeta has a pointer receiver.
func (q NodeServiceQuery) PartitionOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.PartitionOrDefault()
}

// deleteCheckTxn deletes a health check in tx, with the sessions that use
// it. It sets the indexes of the service of the check. A node check changes
// each service of the node.
func (s *Store) deleteCheckTxn(tx WriteTxn, idx uint64, node string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	hc, err := tx.First(tableChecks, indexID,
		NodeCheckQuery{
			EnterpriseMeta: *entMeta,
			Node:           node,
			CheckID:        string(checkID),
			PeerName:       peerName,
		})
	if err != nil {
		return fmt.Errorf("check lookup failed: %w", err)
	}
	if hc == nil {
		return nil
	}
	existing := asType[*structs.HealthCheck](hc)
	if err := updateDeletedCheckIndexesTxn(tx, idx, existing, entMeta); err != nil {
		return err
	}
	if err := tx.Delete(tableChecks, hc); err != nil {
		return fmt.Errorf("failed removing check: %w", err)
	}
	if err := catalogUpdateCheckIndexes(tx, idx, entMeta, peerName); err != nil {
		return err
	}
	if peerName != "" {
		return nil
	}
	return s.deleteCheckSessionsTxn(tx, idx, existing)
}

// updateDeletedCheckIndexesTxn sets the indexes of the services that a
// deleted check changes. A service check changes its service. A node check
// changes each service of the node.
func updateDeletedCheckIndexesTxn(tx WriteTxn, idx uint64, existing *structs.HealthCheck, entMeta *acl.EnterpriseMeta) error {
	if existing.ServiceID == "" {
		if err := updateAllServiceIndexesOfNode(tx, idx, existing.Node, &existing.EnterpriseMeta, existing.PeerName); err != nil {
			return fmt.Errorf("failed to update services linked to deleted healthcheck: %w", err)
		}
		return catalogUpdateServicesIndexes(tx, idx, entMeta, existing.PeerName)
	}
	if err := catalogUpdateServiceIndexes(tx, idx, existing.ServiceName, &existing.EnterpriseMeta, existing.PeerName); err != nil {
		return err
	}
	svcRaw, err := tx.First(tableServices, indexID,
		NodeServiceQuery{
			EnterpriseMeta: existing.EnterpriseMeta,
			Node:           existing.Node,
			Service:        existing.ServiceID,
			PeerName:       existing.PeerName,
		})
	if err != nil {
		return fmt.Errorf("failed retrieving service from state store: %w", err)
	}
	// The service of a check exists, because a service delete deletes its
	// checks first.
	svc := asType[*structs.ServiceNode](svcRaw)
	return catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName)
}

// CombinedCheckServiceNodes gives the instances of a service, with their
// nodes and checks, and the connect instances of the service.
func (s *Store) CombinedCheckServiceNodes(ws memdb.WatchSet, service structs.ServiceName, peerName string) (uint64, structs.CheckServiceNodes, error) {
	idx, resp, err := s.CheckServiceNodes(ws, service.Name, &service.EnterpriseMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get downstream nodes for %q: %w", service, err)
	}
	connectIdx, csn, err := s.CheckConnectServiceNodes(ws, service.Name, &service.EnterpriseMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get downstream connect nodes for %q: %w", service, err)
	}
	return max(idx, connectIdx), append(resp, csn...), nil
}

// CheckServiceNodes gives the instances of a service with their nodes and
// checks.
func (s *Store) CheckServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	return s.checkServiceNodes(ws, serviceName, false, entMeta, peerName)
}

// CheckConnectServiceNodes gives the connect instances of a service with
// their nodes and checks. A connect instance is a proxy, a connect native
// instance or a terminating gateway of the service.
func (s *Store) CheckConnectServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	return s.checkServiceNodes(ws, serviceName, true, entMeta, peerName)
}

// CheckIngressServiceNodes gives the instances of the services behind the
// ingress gateways of a service, with their nodes and checks.
func (s *Store) CheckIngressServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	maxIdx, nodes, err := gatewayNodesTxn(tx, ws, serviceName, structs.ServiceKindIngressGateway, entMeta)
	if err != nil {
		return 0, nil, err
	}
	names := make(map[structs.ServiceName]struct{}, len(nodes))
	for _, n := range nodes {
		names[n.CompoundServiceName().ServiceName] = struct{}{}
	}
	var results structs.CheckServiceNodes
	for sn := range names {
		idx, n, csnErr := checkServiceNodesTxn(tx, ws, sn.Name, false, &sn.EnterpriseMeta, structs.DefaultPeerKeyword)
		if csnErr != nil {
			return 0, nil, csnErr
		}
		maxIdx = max(maxIdx, idx)
		results = append(results, n...)
	}
	return maxIdx, results, nil
}

// gatewayNodesTxn gives the instances of the gateways of a kind that link to
// a service. It adds the watch channels of the gateway services to ws.
func gatewayNodesTxn(tx ReadTxn, ws memdb.WatchSet, service string, kind structs.ServiceKind, entMeta *acl.EnterpriseMeta) (uint64, structs.ServiceNodes, error) {
	maxIdx, nodes, err := serviceGatewayNodes(tx, ws, service, kind, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway nodes lookup: %w", err)
	}
	idx, chans := maxIndexAndWatchChsForServiceNodes(tx, nodes, false)
	for _, ch := range chans {
		ws.Add(ch)
	}
	return max(maxIdx, idx), nodes, nil
}

// checkServiceNodes gives the instances of a service, or its connect
// instances, with their nodes and checks.
func (s *Store) checkServiceNodes(ws memdb.WatchSet, serviceName string, connect bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return checkServiceNodesTxn(tx, ws, serviceName, connect, entMeta, peerName)
}

// checkServiceNodesTxn gives the instances of a service, or its connect
// instances, with their nodes and checks. A connect query of a local service
// also gives the terminating gateways of the service. Then a service can
// have sidecars on some instances and a gateway for the other instances.
//
// When each service name of the result has an index with a watch channel,
// the query watches only these channels. A large service then does not hit
// the watch limit of ws.
func checkServiceNodesTxn(tx ReadTxn, ws memdb.WatchSet, serviceName string, connect bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	index := indexService
	if connect {
		index = indexConnect
	}
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          serviceName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	iter, err := tx.Get(tableServices, index, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	results := collectServiceNodes(iter)
	serviceNames := serviceNamesOf(results)

	var idx uint64
	if connect && peerName == "" {
		gwIdx, nodes, gwErr := serviceGatewayNodes(tx, ws, serviceName, structs.ServiceKindTerminatingGateway, entMeta)
		if gwErr != nil {
			return 0, nil, fmt.Errorf("failed gateway nodes lookup: %w", gwErr)
		}
		idx = gwIdx
		for _, node := range nodes {
			results = append(results, node)
			serviceNames[structs.NewServiceName(node.ServiceName, &node.EnterpriseMeta)] = struct{}{}
		}
	}

	svcIdx, optimized := watchServiceNamesTxn(tx, ws, serviceNames, peerName)
	if len(serviceNames) == 0 {
		// Use the index of the last delete, so that the index does not go
		// back when the last instance goes away.
		svcIdx = maxIndexForService(tx, serviceName, false, true, entMeta, peerName)
	}
	idx = max(idx, svcIdx)

	// The memdb functions accept a nil watch set. It adds no watch.
	var fallbackWS memdb.WatchSet
	if !optimized {
		fallbackWS = ws
		fallbackWS.Add(iter.WatchCh())
	} else if connect {
		// Watch the connect index too. Then a proxy with a new service name
		// wakes the query.
		ws.Add(iter.WatchCh())
	}
	return parseCheckServiceNodes(tx, fallbackWS, idx, results, entMeta, peerName)
}

// collectServiceNodes gives each service instance of iter.
func collectServiceNodes(iter memdb.ResultIterator) structs.ServiceNodes {
	var results structs.ServiceNodes
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		results = append(results, asType[*structs.ServiceNode](raw))
	}
	return results
}

// serviceNamesOf gives the set of the service names of the instances.
func serviceNamesOf(nodes structs.ServiceNodes) map[structs.ServiceName]struct{} {
	names := make(map[structs.ServiceName]struct{}, 2)
	for _, sn := range nodes {
		names[structs.NewServiceName(sn.ServiceName, &sn.EnterpriseMeta)] = struct{}{}
	}
	return names
}

// watchServiceNamesTxn gives the max raft index of the service names, and
// adds the watch channel of each index to ws. It tells if each name has a
// watch channel. An empty set of names gives false.
func watchServiceNamesTxn(tx ReadTxn, ws memdb.WatchSet, names map[structs.ServiceName]struct{}, peerName string) (idx uint64, optimized bool) {
	optimized = len(names) > 0
	for n := range names {
		si := serviceIndexOf(tx, n.Name, true, true, &n.EnterpriseMeta, peerName)
		idx = max(idx, si.idx)
		if si.ch == nil {
			optimized = false
			continue
		}
		ws.Add(si.ch)
	}
	return idx, optimized
}

// CheckServiceTagNodes gives the instances of a service with all of the
// tags, with their nodes and checks.
func (s *Store) CheckServiceTagNodes(ws memdb.WatchSet, serviceName string, tags []string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{Value: serviceName, EnterpriseMeta: *entMeta, PeerName: peerName}
	iter, err := tx.Get(tableServices, indexService, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	serviceExists := false
	var results structs.ServiceNodes
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		svc := asType[*structs.ServiceNode](raw)
		serviceExists = true
		if !serviceTagsFilter(svc, tags) {
			results = append(results, svc)
		}
	}
	idx := maxIndexForService(tx, serviceName, serviceExists, true, entMeta, peerName)
	return parseCheckServiceNodes(tx, ws, idx, results, entMeta, peerName)
}

// GatewayServices gives the services that link to a gateway.
func (s *Store) GatewayServices(ws memdb.WatchSet, gateway string, entMeta *acl.EnterpriseMeta) (uint64, structs.GatewayServices, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	iter, err := tx.Get(tableGatewayServices, indexGateway, structs.NewServiceName(gateway, entMeta))
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway services lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	maxIdx, results, err := collectGatewayServices(tx, ws, iter)
	if err != nil {
		return 0, nil, err
	}
	return max(maxIdx, maxIndexTxn(tx, tableGatewayServices)), results, nil
}

// ServiceGateways gives the instances of the gateways of a kind that link
// to a service, with their nodes and checks. The gateway links are local
// only, because peering replication removes the gateways.
func (s *Store) ServiceGateways(ws memdb.WatchSet, service string, kind structs.ServiceKind, entMeta acl.EnterpriseMeta) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	maxIdx, nodes, err := gatewayNodesTxn(tx, ws, service, kind, &entMeta)
	if err != nil {
		return 0, nil, err
	}
	return parseCheckServiceNodes(tx, ws, maxIdx, nodes, &entMeta, structs.DefaultPeerKeyword)
}

// VirtualIPForService gives the virtual IP of a service, or "" when the
// service has no virtual IP.
func (s *Store) VirtualIPForService(psn structs.PeeredServiceName) (string, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	vip, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return "", fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	if vip == nil {
		return "", nil
	}
	entry := asType[ServiceVirtualIP](vip)
	return entry.IPWithOffset()
}

// ServiceVirtualIPs gives each service virtual IP.
func (s *Store) ServiceVirtualIPs() (uint64, []ServiceVirtualIP, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return servicesVirtualIPsTxn(tx, nil)
}

// servicesVirtualIPsTxn gives each service virtual IP.
func servicesVirtualIPsTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, []ServiceVirtualIP, error) {
	iter, err := tx.Get(tableServiceVirtualIPs, indexID)
	if err != nil {
		return 0, nil, err
	}
	ws.Add(iter.WatchCh())
	return maxIndexWatchTxn(tx, nil, tableServiceVirtualIPs), collectVirtualIPs(iter), nil
}

// collectVirtualIPs gives each service virtual IP of iter.
func collectVirtualIPs(iter memdb.ResultIterator) []ServiceVirtualIP {
	var vips []ServiceVirtualIP
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		vips = append(vips, asType[ServiceVirtualIP](raw))
	}
	return vips
}

// ServiceManualVIPs gives the virtual IP row of a service, with its manual
// IPs, or nil.
func (s *Store) ServiceManualVIPs(psn structs.PeeredServiceName) (*ServiceVirtualIP, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return serviceVIPsTxn(tx, psn)
}

// serviceVIPsTxn gives the virtual IP row of a service, or nil.
func serviceVIPsTxn(tx ReadTxn, psn structs.PeeredServiceName) (*ServiceVirtualIP, error) {
	vip, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return nil, fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	if vip == nil {
		return nil, nil
	}
	entry := asType[ServiceVirtualIP](vip)
	return &entry, nil
}

// VirtualIPsForAllImportedServices gives the virtual IPs of the services
// that the partition of entMeta imports from its peers. It ignores the
// namespace.
func (s *Store) VirtualIPsForAllImportedServices(ws memdb.WatchSet, entMeta acl.EnterpriseMeta) (uint64, []ServiceVirtualIP, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	q := Query{
		EnterpriseMeta: entMeta,
		// The peer name "*" gives the rows of all the peers.
		PeerName: "*",
	}
	iter, err := tx.Get(tableServiceVirtualIPs, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service virtual IP lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	idx := maxIndexTxn(tx, partitionedIndexEntryName(tableServiceVirtualIPs+".imported", entMeta.PartitionOrDefault()))
	// The key has the peer name in front of the partition, so the query gives
	// the rows of all partitions.
	partition := acl.EnterpriseMeta{Partition: entMeta.PartitionOrEmpty(), Namespace: acl.WildcardName}
	vips := slices.DeleteFunc(collectVirtualIPs(iter), func(vip ServiceVirtualIP) bool {
		return !partition.Matches(&vip.Service.ServiceName.EnterpriseMeta)
	})
	return idx, vips, nil
}

// ServiceNamesOfKind gives the service names of a kind in all partitions
// and namespaces.
func (s *Store) ServiceNamesOfKind(ws memdb.WatchSet, kind structs.ServiceKind) (uint64, []*KindServiceName, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	wildcardMeta := structs.WildcardEnterpriseMetaInPartition(structs.WildcardSpecifier)
	return serviceNamesOfKindTxn(tx, ws, kind, *wildcardMeta)
}

// serviceNamesOfKindTxn gives the service names of a kind. The index is the
// index of the kind in the partition and namespace of entMeta.
func serviceNamesOfKindTxn(tx ReadTxn, ws memdb.WatchSet, kind structs.ServiceKind, entMeta acl.EnterpriseMeta) (uint64, []*KindServiceName, error) {
	iter, err := tx.Get(tableKindServiceNames, indexKind, Query{Value: string(kind), EnterpriseMeta: entMeta})
	if err != nil {
		return 0, nil, err
	}
	ws.Add(iter.WatchCh())

	var names []*KindServiceName
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		names = append(names, asType[*KindServiceName](raw))
	}

	var idx uint64
	switch {
	case entMeta.PartitionOrDefault() == structs.WildcardSpecifier:
		idx = kindServiceNamesMaxIndex(tx, ws, kind.Normalized())
	case entMeta.NamespaceOrDefault() == structs.WildcardSpecifier:
		idx = kindServiceNamesMaxIndex(tx, ws, partitionedIndexEntryName(kind.Normalized(), entMeta.PartitionOrDefault()))
	default:
		idx = kindServiceNamesMaxIndex(tx, ws, partitionedAndNamespacedIndexEntryName(kind.Normalized(), &entMeta))
	}
	return idx, names, nil
}

// fallbackWatch holds the watch channels of whole tables. A query adds one
// of them to the watch set in place of a row channel when the watch set is
// at its limit.
type fallbackWatch struct {
	nodes    <-chan struct{}
	services <-chan struct{}
	checks   <-chan struct{}
}

// parseCheckServiceNodes adds the node and the checks to each service
// instance. It gives idx as the index of the result.
func parseCheckServiceNodes(
	tx ReadTxn, ws memdb.WatchSet, idx uint64,
	services structs.ServiceNodes,
	entMeta *acl.EnterpriseMeta,
	peerName string,
) (uint64, structs.CheckServiceNodes, error) {
	// The API gives nil for an empty result.
	if len(services) == 0 {
		return idx, nil, nil
	}
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %w", err)
	}
	allChecks, err := tx.Get(tableChecks, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed checks lookup: %w", err)
	}
	fallback := fallbackWatch{nodes: allNodes.WatchCh(), checks: allChecks.WatchCh()}

	results := make(structs.CheckServiceNodes, 0, len(services))
	for _, sn := range services {
		csn, csnErr := checkServiceNodeTxn(tx, ws, sn, fallback)
		if csnErr != nil {
			return 0, nil, csnErr
		}
		results = append(results, csn)
	}
	return idx, results, nil
}

// checkServiceNodeTxn gives a service instance with its node, the checks of
// the node and the checks of the instance.
func checkServiceNodeTxn(tx ReadTxn, ws memdb.WatchSet, sn *structs.ServiceNode, fallback fallbackWatch) (structs.CheckServiceNode, error) {
	watchCh, n, err := tx.FirstWatch(tableNodes, indexID, Query{
		Value:          sn.Node,
		EnterpriseMeta: sn.EnterpriseMeta,
		PeerName:       sn.PeerName,
	})
	if err != nil {
		return structs.CheckServiceNode{}, fmt.Errorf("failed node lookup: %w", err)
	}
	ws.AddWithLimit(watchLimit, watchCh, fallback.nodes)
	if n == nil {
		return structs.CheckServiceNode{}, ErrMissingNode
	}

	// The node checks have no service ID. They apply to each service of the
	// node.
	nodeChecks := NodeServiceQuery{
		Node:           sn.Node,
		EnterpriseMeta: *sn.WithWildcardNamespace(),
		PeerName:       sn.PeerName,
	}
	checks, err := appendChecksTxn(tx, ws, nil, &nodeChecks, fallback.checks)
	if err != nil {
		return structs.CheckServiceNode{}, err
	}
	serviceChecks := NodeServiceQuery{
		Node:           sn.Node,
		Service:        sn.ServiceID,
		EnterpriseMeta: sn.EnterpriseMeta,
		PeerName:       sn.PeerName,
	}
	checks, err = appendChecksTxn(tx, ws, checks, &serviceChecks, fallback.checks)
	if err != nil {
		return structs.CheckServiceNode{}, err
	}
	return structs.CheckServiceNode{
		Node:    asType[*structs.Node](n),
		Service: sn.ToNodeService(),
		Checks:  checks,
	}, nil
}

// appendChecksTxn appends the checks of q to checks.
func appendChecksTxn(tx ReadTxn, ws memdb.WatchSet, checks structs.HealthChecks, q *NodeServiceQuery, fallbackCh <-chan struct{}) (structs.HealthChecks, error) {
	iter, err := tx.Get(tableChecks, indexNodeService, *q)
	if err != nil {
		return nil, fmt.Errorf("failed checks lookup: %w", err)
	}
	ws.AddWithLimit(watchLimit, iter.WatchCh(), fallbackCh)
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		checks = append(checks, asType[*structs.HealthCheck](raw))
	}
	return checks, nil
}

// NodeInfo gives a node with its services and checks.
func (s *Store) NodeInfo(ws memdb.WatchSet, node string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.NodeDump, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogMaxIndex(tx, entMeta, peerName, true)
	nodes, err := tx.Get(tableNodes, indexID, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed node lookup: %w", err)
	}
	ws.Add(nodes.WatchCh())
	return parseNodes(tx, ws, idx, nodes, entMeta, peerName)
}

// NodeDump gives each node with its services and checks. The query reads
// each node, service and check, and it has no filter, so the result can be
// large.
func (s *Store) NodeDump(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.NodeDump, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}
	idx := catalogMaxIndex(tx, entMeta, peerName, true)
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	nodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed node lookup: %w", err)
	}
	ws.Add(nodes.WatchCh())
	return parseNodes(tx, ws, idx, nodes, entMeta, peerName)
}

// ServiceDump gives each service instance with its node and checks. When
// useKind is true, it gives only the instances of kind.
func (s *Store) ServiceDump(ws memdb.WatchSet, kind structs.ServiceKind, useKind bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	if useKind {
		return serviceDumpKindTxn(tx, ws, kind, entMeta, peerName)
	}
	return serviceDumpAllTxn(tx, ws, entMeta, peerName)
}

// serviceDumpAllTxn gives each service instance of a peer with its node and
// checks. It watches the catalog indexes of the peer. A write of a service,
// a node or a check of the peer changes these indexes.
func serviceDumpAllTxn(tx ReadTxn, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	idx := catalogMaxIndexWatch(tx, ws, entMeta, peerName, true)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	services, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	results := collectServiceNodes(services)
	return parseCheckServiceNodes(tx, nil, idx, results, entMeta, peerName)
}

// serviceDumpKindTxn gives each service instance of a kind with its node and
// checks. It watches only the index of the kind. A write of a service, a
// node or a check changes the index of each kind that it touches.
func serviceDumpKindTxn(tx ReadTxn, ws memdb.WatchSet, kind structs.ServiceKind, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	idx := catalogServiceKindMaxIndex(tx, ws, kind, entMeta, peerName)
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		Value:          string(kind),
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	services, err := tx.Get(tableServices, indexKind, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	results := collectServiceNodes(services)
	return parseCheckServiceNodes(tx, nil, idx, results, entMeta, peerName)
}

// parseNodes gives each node of iter with its services and checks.
func parseNodes(tx ReadTxn, ws memdb.WatchSet, idx uint64,
	iter memdb.ResultIterator, entMeta *acl.EnterpriseMeta, peerName string,
) (uint64, structs.NodeDump, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allServices, err := tx.Get(tableServices, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed services lookup: %w", err)
	}
	allChecks, err := tx.Get(tableChecks, indexID+"_prefix", entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed checks lookup: %w", err)
	}
	fallback := fallbackWatch{services: allServices.WatchCh(), checks: allChecks.WatchCh()}

	var results structs.NodeDump
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		dump, dumpErr := nodeInfoTxn(tx, ws, asType[*structs.Node](raw), entMeta, fallback)
		if dumpErr != nil {
			return 0, nil, dumpErr
		}
		results = append(results, dump)
	}
	return idx, results, nil
}

// nodeInfoTxn gives a node with its services and checks.
func nodeInfoTxn(tx ReadTxn, ws memdb.WatchSet, node *structs.Node, entMeta *acl.EnterpriseMeta, fallback fallbackWatch) (*structs.NodeInfo, error) {
	dump := &structs.NodeInfo{
		ID:              node.ID,
		Node:            node.Node,
		Partition:       node.Partition,
		PeerName:        node.PeerName,
		Address:         node.Address,
		TaggedAddresses: node.TaggedAddresses,
		Meta:            node.Meta,
	}
	// The key of a node has the partition of the node. A dump of each
	// partition uses the partition of the node (ADR-0025).
	nodeMeta := acl.NewEnterpriseMetaWithPartition(node.PartitionOrDefault(), entMeta.NamespaceOrDefault())
	services, err := catalogServiceListByNode(tx, node.Node, &nodeMeta, node.PeerName, true)
	if err != nil {
		return nil, fmt.Errorf("failed services lookup: %w", err)
	}
	ws.AddWithLimit(watchLimit, services.WatchCh(), fallback.services)
	for raw := services.Next(); raw != nil; raw = services.Next() {
		ns := asType[*structs.ServiceNode](raw).ToNodeService()
		setVersionMeta(dump, ns)
		dump.Services = append(dump.Services, ns)
	}

	checks, err := catalogListChecksByNode(tx, Query{
		Value:          node.Node,
		EnterpriseMeta: nodeMeta,
		PeerName:       node.PeerName,
	})
	if err != nil {
		return nil, fmt.Errorf("failed node lookup: %w", err)
	}
	ws.AddWithLimit(watchLimit, checks.WatchCh(), fallback.checks)
	dump.Checks = collectChecks(checks)
	return dump, nil
}

// setVersionMeta copies the version of the server service to the metadata
// of a node dump, when the metadata has no version. The metadata map of the
// dump is the map of the stored node, so it copies the map before the
// write.
func setVersionMeta(dump *structs.NodeInfo, ns *structs.NodeService) {
	if ns.ID != structs.ConsulServiceID || ns.Meta["version"] == "" {
		return
	}
	if _, ok := dump.Meta[structs.MetaConsulVersion]; ok {
		return
	}
	meta := make(map[string]string, len(dump.Meta)+1)
	stdmaps.Copy(meta, dump.Meta)
	meta[structs.MetaConsulVersion] = ns.Meta["version"]
	dump.Meta = meta
}

// checkSessionsTxn gives the sessions that use a health check.
func checkSessionsTxn(tx ReadTxn, hc *structs.HealthCheck) ([]*sessionCheck, error) {
	mappings, err := tx.Get(tableSessionChecks, indexNodeCheck, MultiQuery{
		Value:          []string{hc.Node, string(hc.CheckID)},
		EnterpriseMeta: hc.EnterpriseMeta,
	})
	if err != nil {
		return nil, fmt.Errorf("failed session checks lookup: %w", err)
	}
	var sessions []*sessionCheck
	for raw := mappings.Next(); raw != nil; raw = mappings.Next() {
		sessions = append(sessions, asType[*sessionCheck](raw))
	}
	return sessions, nil
}

// updateGatewayServices writes the gateway-services rows of an ingress or a
// terminating gateway config entry.
func updateGatewayServices(tx WriteTxn, idx uint64, conf structs.ConfigEntry, entMeta *acl.EnterpriseMeta) error {
	gateway := structs.NewServiceName(conf.GetName(), entMeta)
	noChange, gatewayServices, err := configGatewayServices(tx, gateway, conf, entMeta)
	if err != nil || noChange {
		return err
	}
	if termConf, ok := conf.(*structs.TerminatingGatewayConfigEntry); ok {
		if vipErr := updateTerminatingGatewayVirtualIPs(tx, idx, termConf, entMeta); vipErr != nil {
			return vipErr
		}
	}

	// Delete the old rows first. Then no row of a removed service stays.
	if _, delErr := tx.DeleteAll(tableGatewayServices, indexGateway, gateway); delErr != nil {
		return fmt.Errorf("failed to truncate gateway services table: %w", delErr)
	}
	for _, svc := range gatewayServices {
		// A wildcard links the gateway to each service in the namespace of
		// the wildcard row, not in the namespace of the gateway (ADR-0024).
		if svc.Service.Name == structs.WildcardSpecifier {
			if nsErr := updateGatewayNamespace(tx, idx, svc, &svc.Service.EnterpriseMeta); nsErr != nil {
				return fmt.Errorf("failed to associate gateway %q with wildcard: %w", gateway.String(), nsErr)
			}
			continue
		}
		// A service that the entry names replaces the row of a wildcard.
		// The service does not get the TLS files of the wildcard.
		if linkErr := updateGatewayService(tx, idx, svc); linkErr != nil {
			return linkErr
		}
	}
	if err := indexUpdateMaxTxn(tx, idx, tableGatewayServices); err != nil {
		return fmt.Errorf("failed updating gateway-services index: %w", err)
	}
	return nil
}

// configGatewayServices gives the gateway-services rows of a gateway config
// entry. noChange is true when the stored entry has the same services.
func configGatewayServices(
	tx ReadTxn,
	gateway structs.ServiceName,
	conf structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (noChange bool, gatewayServices structs.GatewayServices, err error) {
	switch entry := conf.(type) {
	case *structs.IngressGatewayConfigEntry:
		return ingressConfigGatewayServices(tx, gateway, entry, entMeta)
	case *structs.TerminatingGatewayConfigEntry:
		return terminatingConfigGatewayServices(tx, gateway, entry, entMeta)
	default:
		return false, nil, fmt.Errorf("config entry kind %q does not need gateway-services", conf.GetKind())
	}
}

// getTermGatewayVirtualIPs assigns a virtual IP to each service of a
// terminating gateway. It gives the tagged addresses of the gateway.
func getTermGatewayVirtualIPs(
	tx WriteTxn,
	idx uint64,
	services []structs.LinkedService,
	entMeta *acl.EnterpriseMeta,
) (map[string]structs.ServiceAddress, error) {
	assert.That(entMeta != nil, "a terminating gateway has enterprise metadata")
	addrs := make(map[string]structs.ServiceAddress, len(services))
	for _, s := range services {
		sn := structs.ServiceName{Name: s.Name, EnterpriseMeta: *entMeta}
		// A terminating gateway does not route to services of a peer.
		psn := structs.PeeredServiceName{ServiceName: sn, Peer: structs.DefaultPeerKeyword}
		vip, err := assignServiceVirtualIP(tx, idx, psn)
		if err != nil {
			return nil, err
		}
		addrs[structs.ServiceGatewayVirtualIPTag(sn)] = structs.ServiceAddress{Address: vip}
	}
	return addrs, nil
}

// updateTerminatingGatewayVirtualIPs sets the virtual IPs of the services of
// a terminating gateway. It does nothing when the servers do not support
// virtual IPs for terminating gateways.
func updateTerminatingGatewayVirtualIPs(tx WriteTxn, idx uint64, conf *structs.TerminatingGatewayConfigEntry, entMeta *acl.EnterpriseMeta) error {
	supported, err := terminatingGatewayVirtualIPsSupported(tx, nil)
	if err != nil || !supported {
		return err
	}
	addrs, err := getTermGatewayVirtualIPs(tx, idx, conf.Services, entMeta)
	if err != nil {
		return err
	}
	removed, err := termGatewayRemovedServices(tx, conf, addrs, entMeta)
	if err != nil {
		return err
	}
	if err := retagTermGatewayInstances(tx, idx, conf.GetName(), addrs, entMeta); err != nil {
		return err
	}
	gatewayName := structs.NewServiceName(conf.GetName(), entMeta)
	return freeTermGatewayVirtualIPs(tx, idx, &gatewayName, removed)
}

// termGatewayRemovedServices gives the services of the stored entry that the
// new entry does not have.
func termGatewayRemovedServices(
	tx ReadTxn,
	conf *structs.TerminatingGatewayConfigEntry,
	addrs map[string]structs.ServiceAddress,
	entMeta *acl.EnterpriseMeta,
) ([]structs.ServiceName, error) {
	_, existing, err := configEntryTxn(tx, nil, conf.GetKind(), conf.GetName(), entMeta)
	if err != nil {
		return nil, fmt.Errorf("failed to get config entry: %w", err)
	}
	stored, ok := existing.(*structs.TerminatingGatewayConfigEntry)
	if !ok {
		return nil, nil
	}
	var removed []structs.ServiceName
	for _, s := range stored.Services {
		sn := structs.ServiceName{Name: s.Name, EnterpriseMeta: *entMeta}
		if _, ok := addrs[structs.ServiceGatewayVirtualIPTag(sn)]; !ok {
			removed = append(removed, sn)
		}
	}
	return removed, nil
}

// retagTermGatewayInstances replaces the virtual IP tags of each instance of
// a terminating gateway with addrs.
func retagTermGatewayInstances(
	tx WriteTxn,
	idx uint64,
	gateway string,
	addrs map[string]structs.ServiceAddress,
	entMeta *acl.EnterpriseMeta,
) error {
	q := Query{Value: gateway, EnterpriseMeta: *entMeta}
	_, svcNodes, err := serviceNodesTxn(tx, nil, indexService, q)
	if err != nil {
		return err
	}
	for _, s := range svcNodes {
		newAddrs := make(map[string]structs.ServiceAddress, len(s.ServiceTaggedAddresses)+len(addrs))
		for key, addr := range s.ServiceTaggedAddresses {
			if !strings.HasPrefix(key, structs.TaggedAddressVirtualIP+":") {
				newAddrs[key] = addr
			}
		}
		stdmaps.Copy(newAddrs, addrs)
		// Do not write the instance again when its tags do not change.
		if reflect.DeepEqual(newAddrs, s.ServiceTaggedAddresses) {
			continue
		}
		newSN := s.PartialClone()
		newSN.ServiceTaggedAddresses = newAddrs
		newSN.ModifyIndex = idx
		if err := catalogInsertService(tx, newSN); err != nil {
			return err
		}
	}
	return nil
}

// freeTermGatewayVirtualIPs frees the virtual IP of each removed service that
// has no connect instance.
func freeTermGatewayVirtualIPs(tx WriteTxn, idx uint64, gateway *structs.ServiceName, removed []structs.ServiceName) error {
	for _, sn := range removed {
		q := Query{Value: sn.Name, EnterpriseMeta: sn.EnterpriseMeta}
		_, nodes, err := serviceNodesTxn(tx, nil, indexConnect, q)
		if err != nil {
			return err
		}
		if len(nodes) > 0 {
			continue
		}
		psn := structs.PeeredServiceName{Peer: structs.DefaultPeerKeyword, ServiceName: sn}
		if err := freeServiceVirtualIP(tx, idx, psn, gateway); err != nil {
			return err
		}
	}
	return nil
}

// ingressConfigGatewayServices gives the gateway-services rows of an ingress
// gateway. noChange is true when the stored entry has the same listeners.
func ingressConfigGatewayServices(
	tx ReadTxn,
	gateway structs.ServiceName,
	entry *structs.IngressGatewayConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (noChange bool, gatewayServices structs.GatewayServices, err error) {
	_, c, err := configEntryTxn(tx, nil, entry.GetKind(), entry.GetName(), entMeta)
	if err != nil {
		return false, nil, fmt.Errorf("failed to get config entry: %w", err)
	}
	if stored, ok := c.(*structs.IngressGatewayConfigEntry); ok && stored != nil &&
		reflect.DeepEqual(stored.Listeners, entry.Listeners) {
		return true, nil, nil
	}
	for _, listener := range entry.Listeners {
		for i := range listener.Services {
			service := &listener.Services[i]
			gatewayServices = append(gatewayServices, &structs.GatewayService{
				Gateway:     gateway,
				Service:     service.ToServiceName(),
				GatewayKind: structs.ServiceKindIngressGateway,
				Hosts:       service.Hosts,
				Port:        listener.Port,
				Protocol:    listener.Protocol,
			})
		}
	}
	return false, gatewayServices, nil
}

// terminatingConfigGatewayServices gives the gateway-services rows of a
// terminating gateway. noChange is true when the stored entry has the same
// services.
func terminatingConfigGatewayServices(
	tx ReadTxn,
	gateway structs.ServiceName,
	entry *structs.TerminatingGatewayConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (noChange bool, gatewayServices structs.GatewayServices, err error) {
	_, c, err := configEntryTxn(tx, nil, entry.GetKind(), entry.GetName(), entMeta)
	if err != nil {
		return false, nil, fmt.Errorf("failed to get config entry: %w", err)
	}
	if stored, ok := c.(*structs.TerminatingGatewayConfigEntry); ok && stored != nil &&
		reflect.DeepEqual(stored.Services, entry.Services) {
		return true, nil, nil
	}
	for _, svc := range entry.Services {
		kind, kindErr := GatewayServiceKind(tx, svc.Name, &svc.EnterpriseMeta)
		if kindErr != nil {
			return false, nil, fmt.Errorf("failed to get gateway service kind for service %s: %w", svc.Name, kindErr)
		}
		gatewayServices = append(gatewayServices, &structs.GatewayService{
			Gateway:     gateway,
			Service:     structs.NewServiceName(svc.Name, &svc.EnterpriseMeta),
			GatewayKind: structs.ServiceKindTerminatingGateway,
			KeyFile:     svc.KeyFile,
			CertFile:    svc.CertFile,
			CAFile:      svc.CAFile,
			SNI:         svc.SNI,
			ServiceKind: kind,
		})
	}
	return false, gatewayServices, nil
}

// GatewayServiceKind gives the kind of a service that a gateway links to. A
// service with an instance is a service. A service-defaults entry with a
// destination is a destination. Other names are unknown.
func GatewayServiceKind(tx ReadTxn, name string, entMeta *acl.EnterpriseMeta) (structs.GatewayServiceKind, error) {
	instance, err := tx.First(tableServices, indexService, Query{
		Value:          name,
		EnterpriseMeta: *entMeta,
	})
	if err != nil {
		return structs.GatewayServiceKindUnknown, err
	}
	if instance != nil {
		return structs.GatewayServiceKindService, nil
	}

	_, entry, err := configEntryTxn(tx, nil, structs.ServiceDefaults, name, entMeta)
	if err != nil || entry == nil {
		return structs.GatewayServiceKindUnknown, err
	}
	sd, ok := entry.(*structs.ServiceConfigEntry)
	if !ok {
		return structs.GatewayServiceKindUnknown, fmt.Errorf("invalid config entry type %T", entry)
	}
	if sd.Destination != nil {
		return structs.GatewayServiceKindDestination, nil
	}
	return structs.GatewayServiceKindUnknown, nil
}

// updateGatewayNamespace links a gateway to each service and each destination
// in the namespace of a wildcard row. It also writes the wildcard row, so a
// service that registers later gets the TLS files of the wildcard.
func updateGatewayNamespace(tx WriteTxn, idx uint64, service *structs.GatewayService, entMeta *acl.EnterpriseMeta) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	if err := linkWildcardServices(tx, idx, service, entMeta); err != nil {
		return err
	}
	if err := linkWildcardDestinations(tx, idx, service, entMeta); err != nil {
		return err
	}
	return updateGatewayService(tx, idx, service)
}

// linkWildcardServices links a gateway to each typical service in a
// namespace. An ingress gateway needs a connect instance. A terminating
// gateway needs an instance that is not connect native.
func linkWildcardServices(tx WriteTxn, idx uint64, wildcard *structs.GatewayService, entMeta *acl.EnterpriseMeta) error {
	q := Query{Value: string(structs.ServiceKindTypical), EnterpriseMeta: *entMeta}
	services, err := tx.Get(tableServices, indexKind, q)
	if err != nil {
		return fmt.Errorf("failed querying services: %w", err)
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		sn := asType[*structs.ServiceNode](raw)
		// Do not link the gateway to the servers.
		if sn.ServiceName == structs.ConsulServiceName {
			continue
		}
		hasConnect, hasNonConnect, instErr := serviceHasConnectInstances(tx, sn.ServiceName, entMeta)
		if instErr != nil {
			return instErr
		}
		if !wildcardLinkWanted(wildcard.GatewayKind, hasConnect, hasNonConnect) {
			continue
		}
		name := structs.NewServiceName(sn.ServiceName, &wildcard.Service.EnterpriseMeta)
		if linkErr := linkFromWildcard(tx, idx, wildcard, name, structs.GatewayServiceKindUnknown); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// linkWildcardDestinations links a gateway to each destination in a
// namespace.
func linkWildcardDestinations(tx WriteTxn, idx uint64, wildcard *structs.GatewayService, entMeta *acl.EnterpriseMeta) error {
	q := ConfigEntryKindQuery{Kind: structs.ServiceDefaults, EnterpriseMeta: *entMeta}
	entries, err := tx.Get(tableConfigEntries, indexID+"_prefix", q)
	if err != nil {
		return fmt.Errorf("failed querying entries: %w", err)
	}
	for raw := entries.Next(); raw != nil; raw = entries.Next() {
		e := asType[*structs.ServiceConfigEntry](raw)
		if e.Destination == nil {
			continue
		}
		name := structs.NewServiceName(e.Name, &wildcard.Service.EnterpriseMeta)
		if linkErr := linkFromWildcard(tx, idx, wildcard, name, structs.GatewayServiceKindDestination); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// wildcardLinkWanted tells if a wildcard of a gateway kind links to a
// service with these instances.
func wildcardLinkWanted(gatewayKind structs.ServiceKind, hasConnect, hasNonConnect bool) bool {
	switch gatewayKind {
	case structs.ServiceKindIngressGateway:
		return hasConnect
	case structs.ServiceKindTerminatingGateway:
		return hasNonConnect
	default:
		return true
	}
}

// linkFromWildcard writes a row that links the gateway of a wildcard row to
// name. A row that the config entry names keeps its values, because that row
// overrides the wildcard.
func linkFromWildcard(
	tx WriteTxn,
	idx uint64,
	wildcard *structs.GatewayService,
	name structs.ServiceName,
	kind structs.GatewayServiceKind,
) error {
	existing, err := tx.First(tableGatewayServices, indexID, wildcard.Gateway, name, wildcard.Port)
	if err != nil {
		return fmt.Errorf("gateway service lookup failed: %w", err)
	}
	if existing != nil {
		return nil
	}
	mapping := wildcard.Clone()
	mapping.Service = name
	mapping.FromWildcard = true
	if kind != structs.GatewayServiceKindUnknown {
		mapping.ServiceKind = kind
	}
	return updateGatewayService(tx, idx, mapping)
}

// serviceHasConnectInstances tells if a service has a connect instance and
// if it has an instance that is not connect native.
func serviceHasConnectInstances(tx ReadTxn, serviceName string, entMeta *acl.EnterpriseMeta) (hasConnect, hasNonConnect bool, err error) {
	query := Query{
		Value:          serviceName,
		EnterpriseMeta: *entMeta,
	}
	svc, err := tx.First(tableServices, indexConnect, query)
	if err != nil {
		return false, false, fmt.Errorf("failed service lookup: %w", err)
	}
	hasConnect = svc != nil

	iter, err := tx.Get(tableServices, indexService, query)
	if err != nil {
		return false, false, fmt.Errorf("failed service lookup: %w", err)
	}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		if !asType[*structs.ServiceNode](raw).ServiceConnect.Native {
			return hasConnect, true, nil
		}
	}
	return hasConnect, false, nil
}

// serviceHasConnectEnabledInstances tells if a service has a connect proxy
// instance or a connect native instance.
func serviceHasConnectEnabledInstances(tx ReadTxn, serviceName string, entMeta *acl.EnterpriseMeta) (bool, error) {
	query := Query{
		Value:          serviceName,
		EnterpriseMeta: *entMeta,
	}
	svc, err := tx.First(tableServices, indexConnect, query)
	if err != nil {
		return false, fmt.Errorf("failed service lookup: %w", err)
	}
	return svc != nil, nil
}

// updateGatewayService writes a gateway-services row. It does not write a
// row that has no change.
func updateGatewayService(tx WriteTxn, idx uint64, mapping *structs.GatewayService) error {
	existing, err := tx.First(tableGatewayServices, indexID, mapping.Gateway, mapping.Service, mapping.Port)
	if err != nil {
		return fmt.Errorf("gateway service lookup failed: %w", err)
	}
	mapping.CreateIndex = idx
	if gs, ok := existing.(*structs.GatewayService); ok && gs != nil {
		mapping.CreateIndex = gs.CreateIndex
		if gs.IsSame(mapping) {
			return nil
		}
	}
	mapping.ModifyIndex = idx

	if err := tx.Insert(tableGatewayServices, mapping); err != nil {
		return fmt.Errorf("failed inserting gateway service mapping: %w", err)
	}
	if err := indexUpdateMaxTxn(tx, idx, tableGatewayServices); err != nil {
		return fmt.Errorf("failed updating gateway-services index: %w", err)
	}
	return nil
}

// checkGatewayWildcardsAndUpdate links svc to each gateway that has a
// wildcard row in the namespace of svc. ns is the instance that the caller
// writes now, or nil.
func checkGatewayWildcardsAndUpdate(tx WriteTxn, idx uint64, svc *structs.ServiceName, ns *structs.NodeService, kind structs.GatewayServiceKind) error {
	wildcards, err := gatewayLinksOf(tx, structs.ServiceName{Name: structs.WildcardSpecifier, EnterpriseMeta: svc.EnterpriseMeta})
	if err != nil {
		return err
	}
	hasConnect, hasNonConnect, err := serviceHasConnectInstances(tx, svc.Name, &svc.EnterpriseMeta)
	if err != nil {
		return err
	}
	// The table does not hold ns yet, so count it here.
	if ns != nil {
		isConnect := ns.Connect.Native || ns.Kind == structs.ServiceKindConnectProxy
		hasConnect = hasConnect || isConnect
		hasNonConnect = hasNonConnect || !isConnect
	}
	// A terminating gateway links to a destination that has no instance.
	if kind == structs.GatewayServiceKindDestination {
		hasNonConnect = true
	}

	for _, wildcard := range wildcards {
		if !wildcardLinkWanted(wildcard.GatewayKind, hasConnect, hasNonConnect) {
			continue
		}
		gatewaySvc := wildcard.Clone()
		gatewaySvc.Service = structs.NewServiceName(svc.Name, &svc.EnterpriseMeta)
		gatewaySvc.FromWildcard = true
		gatewaySvc.ServiceKind = kind
		if linkErr := updateGatewayService(tx, idx, gatewaySvc); linkErr != nil {
			return fmt.Errorf("failed to associate service %q with gateway %q: %w",
				gatewaySvc.Service.String(), gatewaySvc.Gateway.String(), linkErr)
		}
	}
	return nil
}

// setGatewayServiceKind sets the service kind of each gateway-services row of
// svc.
func setGatewayServiceKind(tx WriteTxn, idx uint64, svc *structs.ServiceName, kind structs.GatewayServiceKind) error {
	links, err := gatewayLinksOf(tx, *svc)
	if err != nil {
		return err
	}
	for _, link := range links {
		if linkErr := setLinkKind(tx, idx, link, kind); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// setLinkKind writes a copy of a gateway-services row with a new service
// kind.
func setLinkKind(tx WriteTxn, idx uint64, link *structs.GatewayService, kind structs.GatewayServiceKind) error {
	updated := link.Clone()
	updated.ServiceKind = kind
	if err := updateGatewayService(tx, idx, updated); err != nil {
		return fmt.Errorf("failed to associate service %q with gateway %q: %w",
			updated.Service.String(), updated.Gateway.String(), err)
	}
	return nil
}

// gatewayLinksOf gives the gateway-services rows of a service name. The
// caller can change the table after the call, because the rows are a copy of
// the iterator.
func gatewayLinksOf(tx ReadTxn, sn structs.ServiceName) ([]*structs.GatewayService, error) {
	iter, err := tx.Get(tableGatewayServices, indexService, sn)
	if err != nil {
		return nil, fmt.Errorf("failed gateway lookup for %q: %w", sn.Name, err)
	}
	var links []*structs.GatewayService
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		links = append(links, asType[*structs.GatewayService](raw))
	}
	return links, nil
}

// cleanupGatewayWildcards updates the gateway-services rows of sn after a
// delete of an instance or of a destination. A row from a wildcard goes away
// when the service has no instance that the gateway kind needs. A row that a
// config entry names stays, and gets the new kind of the service.
func cleanupGatewayWildcards(tx WriteTxn, idx uint64, sn structs.ServiceName, cleaningUpDestination bool) error {
	links, err := gatewayLinksOf(tx, sn)
	if err != nil {
		return err
	}
	hasConnect, hasNonConnect, err := remainingGatewayTargets(tx, sn, cleaningUpDestination)
	if err != nil {
		return err
	}
	kind, err := GatewayServiceKind(tx, sn.Name, &sn.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed to get gateway service kind for service %s: %w", sn.Name, err)
	}
	for _, link := range links {
		if linkErr := cleanupGatewayLink(tx, idx, link, kind, hasConnect, hasNonConnect); linkErr != nil {
			return linkErr
		}
	}
	return nil
}

// remainingGatewayTargets tells if sn still has a connect instance, and if
// it still has a target for a terminating gateway. A target for a
// terminating gateway is an instance that is not connect native, or a
// destination that the caller does not delete now.
func remainingGatewayTargets(tx ReadTxn, sn structs.ServiceName, cleaningUpDestination bool) (hasConnect, hasNonConnect bool, err error) {
	hasConnect, hasNonConnect, err = serviceHasConnectInstances(tx, sn.Name, &sn.EnterpriseMeta)
	if err != nil || hasNonConnect || cleaningUpDestination {
		return hasConnect, hasNonConnect, err
	}
	isDestination, err := serviceIsDestination(tx, sn)
	return hasConnect, isDestination, err
}

// cleanupGatewayLink sets the kind of a row that a config entry names, and
// deletes a row from a wildcard that has no target now.
func cleanupGatewayLink(
	tx WriteTxn,
	idx uint64,
	link *structs.GatewayService,
	kind structs.GatewayServiceKind,
	hasConnect, hasNonConnect bool,
) error {
	if !link.FromWildcard {
		return setLinkKind(tx, idx, link, kind)
	}
	if wildcardLinkWanted(link.GatewayKind, hasConnect, hasNonConnect) {
		return nil
	}
	if err := tx.Delete(tableGatewayServices, link); err != nil {
		return fmt.Errorf("failed to truncate gateway services table: %w", err)
	}
	if err := indexUpdateMaxTxn(tx, idx, tableGatewayServices); err != nil {
		return fmt.Errorf("failed updating gateway-services index: %w", err)
	}
	return nil
}

// serviceIsDestination tells if a service-defaults entry of sn has a
// destination.
func serviceIsDestination(tx ReadTxn, sn structs.ServiceName) (bool, error) {
	q := configentry.NewKindName(structs.ServiceDefaults, sn.Name, &sn.EnterpriseMeta)
	existing, err := tx.First(tableConfigEntries, indexID, q)
	if err != nil {
		return false, fmt.Errorf("failed config entry lookup: %w", err)
	}
	entry, ok := existing.(*structs.ServiceConfigEntry)
	return ok && entry.Destination != nil, nil
}

// DumpGatewayServices gives each gateway-services row, except the wildcard
// rows and the ingress rows from a wildcard with a different protocol.
func (s *Store) DumpGatewayServices(ws memdb.WatchSet) (uint64, structs.GatewayServices, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	iter, err := tx.Get(tableGatewayServices, indexID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to dump gateway-services: %w", err)
	}
	ws.Add(iter.WatchCh())

	maxIdx, results, err := collectGatewayServices(tx, ws, iter)
	if err != nil {
		return 0, nil, err
	}
	return max(maxIdx, maxIndexTxn(tx, tableGatewayServices)), results, nil
}

// collectGatewayServices gives the rows of iter, except the wildcard rows and
// the ingress rows from a wildcard with a different protocol.
func collectGatewayServices(tx ReadTxn, ws memdb.WatchSet, iter memdb.ResultIterator) (maxIdx uint64, results structs.GatewayServices, err error) {
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		gs := asType[*structs.GatewayService](raw)
		maxIdx = max(maxIdx, gs.ModifyIndex)
		if gs.Service.Name == structs.WildcardSpecifier {
			continue
		}
		idx, matches, matchErr := checkProtocolMatch(tx, ws, gs)
		if matchErr != nil {
			return 0, nil, fmt.Errorf("failed checking protocol: %w", matchErr)
		}
		maxIdx = max(maxIdx, idx)
		if matches {
			results = append(results, gs)
		}
	}
	return maxIdx, results, nil
}

// serviceGatewayNodes gives the instances of each gateway of kind that links
// to a local service.
func serviceGatewayNodes(
	tx ReadTxn,
	ws memdb.WatchSet,
	service string,
	kind structs.ServiceKind,
	entMeta *acl.EnterpriseMeta,
) (maxIdx uint64, ret structs.ServiceNodes, err error) {
	gws, err := tx.Get(tableGatewayServices, indexService, structs.NewServiceName(service, entMeta))
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway lookup: %w", err)
	}
	// This watch fires when a config entry links a gateway to the service
	// later.
	ws.Add(gws.WatchCh())

	for raw := gws.Next(); raw != nil; raw = gws.Next() {
		mapping := asType[*structs.GatewayService](raw)
		if mapping.GatewayKind != kind {
			continue
		}
		maxIdx = max(maxIdx, mapping.ModifyIndex)
		idx, nodes, gwErr := gatewayInstances(tx, ws, mapping.Gateway)
		if gwErr != nil {
			return 0, nil, gwErr
		}
		maxIdx = max(maxIdx, idx)
		ret = append(ret, nodes...)
	}
	return maxIdx, ret, nil
}

// gatewayInstances gives the instances of a gateway service. The index does
// not go back when the last instance goes away.
func gatewayInstances(tx ReadTxn, ws memdb.WatchSet, gateway structs.ServiceName) (idx uint64, nodes structs.ServiceNodes, err error) {
	q := Query{
		Value:          gateway.Name,
		EnterpriseMeta: gateway.EnterpriseMeta,
	}
	iter, err := tx.Get(tableServices, indexService, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %w", err)
	}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		nodes = append(nodes, asType[*structs.ServiceNode](raw))
	}
	exists := len(nodes) > 0
	idx = maxIndexForService(tx, gateway.Name, exists, false, &gateway.EnterpriseMeta, structs.DefaultPeerKeyword)
	// Wake the query when the gateway registers after its config entry.
	if !exists {
		ws.Add(iter.WatchCh())
	}
	return idx, nodes, nil
}

// checkProtocolMatch tells if a gateway-services row stays in the results.
// An ingress row from a wildcard stays only when its protocol is the protocol
// of the discovery chain of the service.
func checkProtocolMatch(tx ReadTxn, ws memdb.WatchSet, svc *structs.GatewayService) (idx uint64, matches bool, err error) {
	if svc.GatewayKind != structs.ServiceKindIngressGateway || !svc.FromWildcard {
		return 0, true, nil
	}
	idx, protocol, err := protocolForService(tx, ws, svc.Service)
	if err != nil {
		return 0, false, err
	}
	return idx, svc.Protocol == protocol, nil
}

// upsertKindServiceName writes the kind-service-names row of a service when
// the table does not have it.
func upsertKindServiceName(tx WriteTxn, idx uint64, kind structs.ServiceKind, name structs.ServiceName) error {
	q := KindServiceNameQuery{Name: name.Name, Kind: kind, EnterpriseMeta: name.EnterpriseMeta}
	existing, err := tx.First(tableKindServiceNames, indexID, q)
	if err != nil || existing != nil {
		return err
	}
	ksn := KindServiceName{
		Kind:    kind,
		Service: name,
		RaftIndex: structs.RaftIndex{
			CreateIndex: idx,
			ModifyIndex: idx,
		},
	}
	if err := tx.Insert(tableKindServiceNames, &ksn); err != nil {
		return fmt.Errorf("failed inserting %s/%s into %s: %w", kind, name.String(), tableKindServiceNames, err)
	}
	return updateKindServiceNamesIndex(tx, idx, kind, name.EnterpriseMeta)
}

// cleanupKindServiceName deletes the kind-service-names row of a service.
func cleanupKindServiceName(tx WriteTxn, idx uint64, name structs.ServiceName, kind structs.ServiceKind) error {
	q := KindServiceNameQuery{Name: name.Name, Kind: kind, EnterpriseMeta: name.EnterpriseMeta}
	if _, err := tx.DeleteAll(tableKindServiceNames, indexID, q); err != nil {
		return fmt.Errorf("failed to delete %s from %s: %w", name, tableKindServiceNames, err)
	}
	return updateKindServiceNamesIndex(tx, idx, kind, name.EnterpriseMeta)
}

// CatalogDump gives each row of the node, service and check tables, in all
// partitions and namespaces.
func (s *Store) CatalogDump() (*structs.CatalogContents, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	nodes, err := dumpTable[*structs.Node](tx, tableNodes)
	if err != nil {
		return nil, err
	}
	services, err := dumpTable[*structs.ServiceNode](tx, tableServices)
	if err != nil {
		return nil, err
	}
	checks, err := dumpTable[*structs.HealthCheck](tx, tableChecks)
	if err != nil {
		return nil, err
	}
	return &structs.CatalogContents{Nodes: nodes, Services: services, Checks: checks}, nil
}

// dumpTable gives each row of a table in the order of its ID index.
func dumpTable[T any](tx ReadTxn, table string) ([]T, error) {
	iter, err := tx.Get(table, indexID)
	if err != nil {
		return nil, fmt.Errorf("failed %s lookup: %w", table, err)
	}
	var rows []T
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		rows = append(rows, asType[T](raw))
	}
	return rows, nil
}
