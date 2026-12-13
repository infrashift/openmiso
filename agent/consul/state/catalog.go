// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	stdmaps "maps"
	"net"
	"reflect"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/lib"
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
	if _, err := validateRegisterRequestTxn(tx, req, restore); err != nil {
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

// Services returns all services along with a list of associated tags.
func (s *Store) Services(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string, joinServiceNodes bool) (uint64, structs.ServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// Get the table index.
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)

	// List all the services.
	services, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying services: %s", err)
	}
	ws.Add(services.WatchCh())

	var result []*structs.ServiceNode
	for service := services.Next(); service != nil; service = services.Next() {
		result = append(result, service.(*structs.ServiceNode))
	}
	if joinServiceNodes {
		parsedResult, err := parseServiceNodes(tx, ws, result, entMeta, peerName)
		if err != nil {
			return 0, nil, fmt.Errorf("failed querying and parsing services :%s", err)
		}
		return idx, parsedResult, nil
	}
	return idx, result, nil
}

func (s *Store) ServiceList(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceList, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return serviceListTxn(tx, ws, entMeta, peerName)
}

func serviceListTxn(tx ReadTxn, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceList, error) {
	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	idx := catalogServicesMaxIndex(tx, entMeta, peerName)

	services, err := tx.Get(tableServices, indexID+"_prefix", Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying services: %s", err)
	}
	ws.Add(services.WatchCh())

	unique := make(map[structs.ServiceName]struct{})
	for service := services.Next(); service != nil; service = services.Next() {
		svc := service.(*structs.ServiceNode)
		unique[svc.CompoundServiceName().ServiceName] = struct{}{}
	}

	results := make(structs.ServiceList, 0, len(unique))
	for sn := range unique {
		results = append(results, structs.ServiceName{Name: sn.Name, EnterpriseMeta: sn.EnterpriseMeta})
	}

	return idx, results, nil
}

// ServicesByNodeMeta returns all services, filtered by the given node metadata.
func (s *Store) ServicesByNodeMeta(ws memdb.WatchSet, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, []*structs.ServiceNode, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// TODO: accept non-pointer value
	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	// Get the table index.
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)

	if nodeIdx := catalogNodesMaxIndex(tx, entMeta, peerName); nodeIdx > idx {
		idx = nodeIdx
	}

	if len(filters) == 0 {
		return idx, nil, nil // ServicesByNodeMeta is never called with an empty map, but just in case make it return no results.
	}

	// Retrieve all of the nodes. We'll do a lookup of just ONE KV pair, which
	// over-matches if multiple pairs are requested, but then in the loop below
	// we'll finish filtering.
	var firstKey, firstValue string
	for firstKey, firstValue = range filters {
		break
	}

	nodes, err := tx.Get(tableNodes, indexMeta, KeyValueQuery{
		Key:            firstKey,
		Value:          firstValue,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %s", err)
	}
	ws.Add(nodes.WatchCh())

	// We don't want to track an unlimited number of services, so we pull a
	// top-level watch to use as a fallback.
	allServices, err := catalogServiceListNoWildcard(tx, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed services lookup: %s", err)
	}
	allServicesCh := allServices.WatchCh()

	var result structs.ServiceNodes
	for node := nodes.Next(); node != nil; node = nodes.Next() {
		n := node.(*structs.Node)
		if len(filters) > 1 && !structs.SatisfiesMetaFilters(n.Meta, filters) {
			continue
		}
		// List all the services on the node
		services, err := catalogServiceListByNode(tx, n.Node, entMeta, n.PeerName, false)
		if err != nil {
			return 0, nil, fmt.Errorf("failed querying services: %s", err)
		}
		ws.AddWithLimit(watchLimit, services.WatchCh(), allServicesCh)

		for service := services.Next(); service != nil; service = services.Next() {
			result = append(result, service.(*structs.ServiceNode))
		}
	}
	return idx, result, nil
}

// maxIndexForService return the maximum Raft Index for a service
// If the index is not set for the service, it will return the missing
// service index.
// The service_last_extinction is set to the last raft index when a service
// was unregistered (or 0 if no services were ever unregistered). This
// allows blocking queries to
//   - return when the last instance of a service is removed
//   - block until an instance for this service is available, or another
//     service is unregistered.
func maxIndexForService(tx ReadTxn, serviceName string, serviceExists, checks bool, entMeta *acl.EnterpriseMeta, peerName string) uint64 {
	idx, _ := maxIndexAndWatchChForService(tx, serviceName, serviceExists, checks, entMeta, peerName)
	return idx
}

// maxIndexAndWatchChForService return the maximum Raft Index for a service. If
// the index is not set for the service, it will return the missing service
// index. The service_last_extinction is set to the last raft index when a
// service was unregistered (or 0 if no services were ever unregistered). This
// allows blocking queries to
//   - return when the last instance of a service is removed
//   - block until an instance for this service is available, or another
//     service is unregistered.
//
// It also _may_ return a watch chan to add to a WatchSet. It will only return
// one if the service exists, and has a service index. If it doesn't then nil is
// returned for the chan. This allows for blocking watchers to _only_ watch this
// one chan in the common case, falling back to watching all touched MemDB
// indexes in more complicated cases.
func maxIndexAndWatchChForService(tx ReadTxn, serviceName string, serviceExists, checks bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, <-chan struct{}) {
	if !serviceExists {
		res, err := catalogServiceLastExtinctionIndex(tx, entMeta, peerName)
		if missingIdx, ok := res.(*IndexEntry); ok && err == nil {
			// Note safe to only watch the extinction index as it's not updated when new instances come along so return nil watchCh
			return missingIdx.Value, nil
		}
	}

	ch, res, err := catalogServiceMaxIndex(tx, serviceName, entMeta, peerName)
	if idx, ok := res.(*IndexEntry); ok && err == nil {
		return idx.Value, ch
	}
	return catalogMaxIndex(tx, entMeta, peerName, checks), nil
}

// Wrapper for maxIndexAndWatchChForService that operates on a list of ServiceNodes
func maxIndexAndWatchChsForServiceNodes(tx ReadTxn,
	nodes structs.ServiceNodes, watchChecks bool,
) (uint64, []<-chan struct{}) {
	var watchChans []<-chan struct{}
	var maxIdx uint64

	seen := make(map[structs.ServiceName]bool)
	for i := 0; i < len(nodes); i++ {
		sn := structs.NewServiceName(nodes[i].ServiceName, &nodes[i].EnterpriseMeta)
		if ok := seen[sn]; !ok {
			idx, svcCh := maxIndexAndWatchChForService(tx, sn.Name, true, watchChecks, &sn.EnterpriseMeta, nodes[i].PeerName)
			if idx > maxIdx {
				maxIdx = idx
			}
			if svcCh != nil {
				watchChans = append(watchChans, svcCh)
			}
			seen[sn] = true
		}
	}

	return maxIdx, watchChans
}

// ConnectServiceNodes returns the nodes associated with a Connect
// compatible destination for the given service name. This will include
// both proxies and native integrations.
func (s *Store) ConnectServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	// TODO: accept non-pointer value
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

// ServiceNodes returns the nodes associated with a given service name.
func (s *Store) ServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	// TODO: accept non-pointer value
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

func serviceNodesTxn(tx ReadTxn, ws memdb.WatchSet, index string, q Query) (uint64, structs.ServiceNodes, error) {
	connect := index == indexConnect
	serviceName := q.Value
	services, err := tx.Get(tableServices, index, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}
	ws.Add(services.WatchCh())

	var results structs.ServiceNodes
	for service := services.Next(); service != nil; service = services.Next() {
		results = append(results, service.(*structs.ServiceNode))
	}

	// If we are querying for Connect nodes, the associated proxy might be a gateway.
	// Gateways are tracked in a separate table, and we append them to the result set.
	// We append rather than replace since it allows users to migrate a service
	// to the mesh with a mix of sidecars and gateways until all its instances have a sidecar.
	var idx uint64
	if connect && q.PeerName == "" {
		// Look up gateway nodes associated with the service
		gwIdx, nodes, gwErr := serviceGatewayNodes(tx, ws, serviceName, structs.ServiceKindTerminatingGateway, &q.EnterpriseMeta)
		if gwErr != nil {
			return 0, nil, fmt.Errorf("failed gateway nodes lookup: %w", gwErr)
		}
		if idx < gwIdx {
			idx = gwIdx
		}

		// Watch for index changes to the gateway nodes
		svcIdx, chans := maxIndexAndWatchChsForServiceNodes(tx, nodes, false)
		if svcIdx > idx {
			idx = svcIdx
		}
		for _, ch := range chans {
			ws.Add(ch)
		}

		for i := 0; i < len(nodes); i++ {
			results = append(results, nodes[i])
		}
	}

	// Fill in the node details.
	results, err = parseServiceNodes(tx, ws, results, &q.EnterpriseMeta, q.PeerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %s", err)
	}

	// Get the table index.
	// TODO (gateways) (freddy) Why do we always consider the main service index here?
	//      This doesn't seem to make sense for Connect when there's more than 1 result
	svcIdx := maxIndexForService(tx, serviceName, len(results) > 0, false, &q.EnterpriseMeta, q.PeerName)
	if idx < svcIdx {
		idx = svcIdx
	}

	return idx, results, nil
}

// ServiceTagNodes returns the nodes associated with a given service, filtering
// out services that don't contain the given tags.
func (s *Store) ServiceTagNodes(ws memdb.WatchSet, service string, tags []string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// TODO: accept non-pointer value
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	services, err := tx.Get(tableServices, indexService, Query{
		Value:          service,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}
	ws.Add(services.WatchCh())

	// Gather all the services and apply the tag filter.
	serviceExists := false
	var results structs.ServiceNodes
	for service := services.Next(); service != nil; service = services.Next() {
		svc := service.(*structs.ServiceNode)
		serviceExists = true
		if !serviceTagsFilter(svc, tags) {
			results = append(results, svc)
		}
	}

	// Fill in the node details.
	results, err = parseServiceNodes(tx, ws, results, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %s", err)
	}
	// Get the table index.
	idx := maxIndexForService(tx, service, serviceExists, false, entMeta, peerName)

	return idx, results, nil
}

// serviceTagFilter returns true (should filter) if the given service node
// doesn't contain the given tag.
func serviceTagFilter(sn *structs.ServiceNode, tag string) bool {
	tag = strings.ToLower(tag)

	// Look for the lower cased version of the tag.
	for _, t := range sn.ServiceTags {
		if strings.ToLower(t) == tag {
			return false
		}
	}

	// If we didn't hit the tag above then we should filter.
	return true
}

// serviceTagsFilter returns true (should filter) if the given service node
// doesn't contain the given set of tags.
func serviceTagsFilter(sn *structs.ServiceNode, tags []string) bool {
	for _, tag := range tags {
		if serviceTagFilter(sn, tag) {
			// If any one of the expected tags was not found, filter the service
			return true
		}
	}

	// If all tags were found, don't filter the service
	return false
}

// ServiceAddressNodes returns the nodes associated with a given service, filtering
// out services that don't match the given serviceAddress
func (s *Store) ServiceAddressNodes(ws memdb.WatchSet, address string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.ServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// List all the services.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	services, err := tx.Get(tableServices, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}
	ws.Add(services.WatchCh())

	// Gather all the services and apply the tag filter.
	var results structs.ServiceNodes
	for service := services.Next(); service != nil; service = services.Next() {
		svc := service.(*structs.ServiceNode)
		if svc.ServiceAddress == address {
			results = append(results, svc)
		} else {
			for _, addr := range svc.ServiceTaggedAddresses {
				if addr.Address == address {
					results = append(results, svc)
					break
				}
			}
		}
	}

	// Fill in the node details.
	results, err = parseServiceNodes(tx, ws, results, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed parsing service nodes: %s", err)
	}
	return 0, results, nil
}

// parseServiceNodes iterates over a services query and fills in the node details,
// returning a ServiceNodes slice.
func parseServiceNodes(tx ReadTxn, ws memdb.WatchSet, services structs.ServiceNodes, entMeta *acl.EnterpriseMeta, peerName string) (structs.ServiceNodes, error) {
	// We don't want to track an unlimited number of nodes, so we pull a
	// top-level watch to use as a fallback.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return nil, fmt.Errorf("failed nodes lookup: %s", err)
	}
	allNodesCh := allNodes.WatchCh()

	// Fill in the node data for each service instance.
	var results structs.ServiceNodes
	for _, sn := range services {
		// Note that we have to clone here because we don't want to
		// modify the node-related fields on the object in the database,
		// which is what we are referencing.
		s := sn.PartialClone()

		// Grab the corresponding node record.
		watchCh, n, err := tx.FirstWatch(tableNodes, indexID, Query{
			Value:          sn.Node,
			EnterpriseMeta: sn.EnterpriseMeta,
			PeerName:       sn.PeerName,
		})
		if err != nil {
			return nil, fmt.Errorf("failed node lookup: %s", err)
		}
		ws.AddWithLimit(watchLimit, watchCh, allNodesCh)

		// Populate the node-related fields. The tagged addresses may be
		// used by agents to perform address translation if they are
		// configured to do that.
		node := n.(*structs.Node)
		s.ID = node.ID
		s.Address = node.Address
		s.Datacenter = node.Datacenter
		s.TaggedAddresses = node.TaggedAddresses
		s.EnterpriseMeta.Merge(node.GetEnterpriseMeta())
		s.NodeMeta = node.Meta

		results = append(results, s)
	}
	return results, nil
}

// NodeService is used to retrieve a specific service associated with the given
// node.
func (s *Store) NodeService(ws memdb.WatchSet, nodeName string, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeService, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// Get the table index.
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)

	// Query the service
	service, err := getNodeServiceTxn(tx, ws, nodeName, serviceID, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying service for node %q: %s", nodeName, err)
	}

	return idx, service, nil
}

func getNodeServiceTxn(tx ReadTxn, ws memdb.WatchSet, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.NodeService, error) {
	sn, err := getServiceNodeTxn(tx, ws, nodeName, serviceID, entMeta, peerName)
	if err != nil {
		return nil, err
	}
	if sn != nil {
		return sn.ToNodeService(), nil
	}
	return nil, nil
}

func getServiceNodeTxn(tx ReadTxn, ws memdb.WatchSet, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (*structs.ServiceNode, error) {
	// TODO: pass non-pointer type for ent meta
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Query the service
	watch, service, err := tx.FirstWatch(tableServices, indexID, NodeServiceQuery{
		EnterpriseMeta: *entMeta,
		Node:           nodeName,
		Service:        serviceID,
		PeerName:       peerName,
	})
	if err != nil {
		return nil, fmt.Errorf("failed querying service for node %q: %s", nodeName, err)
	}
	ws.Add(watch)

	if service != nil {
		return service.(*structs.ServiceNode), nil
	}

	return nil, nil
}

// ServiceNode is used to retrieve a specific service by service ID and node ID or name.
func (s *Store) ServiceNode(nodeID, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.ServiceNode, error) {
	var (
		node *structs.Node
		err  error
	)
	if nodeID != "" {
		_, node, err = s.GetNodeID(types.NodeID(nodeID), entMeta, peerName)
		if err != nil {
			return 0, nil, fmt.Errorf("Failure looking up node by ID %s: %w", nodeID, err)
		}
	} else if nodeName != "" {
		_, node, err = s.GetNode(nodeName, entMeta, peerName)
		if err != nil {
			return 0, nil, fmt.Errorf("Failure looking up node by name %s: %w", nodeName, err)
		}
	} else {
		return 0, nil, fmt.Errorf("Node ID or name required to lookup the service")
	}
	if node == nil {
		return 0, nil, ErrNodeNotFound
	}

	tx := s.db.Txn(false)
	defer tx.Abort()

	// Get the table index.
	idx := catalogServicesMaxIndex(tx, entMeta, peerName)

	// Query the service
	service, err := getServiceNodeTxn(tx, nil, node.Node, serviceID, entMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed querying service for node %q: %w", node.Node, err)
	}
	if service != nil {
		service.ID = node.ID
	}

	return idx, service, nil
}

func (s *Store) nodeServices(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string, allowWildcard bool) (bool, uint64, *structs.Node, memdb.ResultIterator, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// TODO: accept non-pointer value for entMeta
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Query the node by node name
	watchCh, n, err := tx.FirstWatch(tableNodes, indexID, Query{
		Value:          nodeNameOrID,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return true, 0, nil, nil, fmt.Errorf("node lookup failed: %s", err)
	}

	if n != nil {
		ws.Add(watchCh)
	} else {
		if len(nodeNameOrID) < minUUIDLookupLen {
			ws.Add(watchCh)
			return true, 0, nil, nil, nil
		}

		// Attempt to lookup the node by its node ID
		iter, err := tx.Get(tableNodes, indexUUID+"_prefix", Query{
			Value:          resizeNodeLookupKey(nodeNameOrID),
			EnterpriseMeta: *entMeta,
			PeerName:       peerName,
		})
		if err != nil {
			ws.Add(watchCh)
			idx := catalogNodeLastExtinctionIndex(tx, entMeta, peerName)
			return true, idx, nil, nil, nil
		}

		n = iter.Next()
		if n == nil {
			// No nodes matched, even with the Node ID: add a watch on the node name.
			ws.Add(watchCh)
			idx := catalogNodeLastExtinctionIndex(tx, entMeta, peerName)
			return true, idx, nil, nil, nil
		}

		idWatchCh := iter.WatchCh()
		if iter.Next() != nil {
			// More than one match present: Watch on the node name channel and return
			// an empty result (node lookups can not be ambiguous).
			ws.Add(watchCh)
			return true, 0, nil, nil, nil
		}

		ws.Add(idWatchCh)
	}

	node := n.(*structs.Node)
	nodeName := node.Node

	// Read all of the services
	services, err := catalogServiceListByNode(tx, nodeName, entMeta, peerName, allowWildcard)
	if err != nil {
		return true, 0, nil, nil, fmt.Errorf("failed querying services for node %q: %s", nodeName, err)
	}
	ws.Add(services.WatchCh())

	// Get the table index.
	idx := catalogNodeMaxIndex(tx, nodeName, entMeta, peerName)

	return false, idx, node, services, nil
}

// NodeServices is used to query service registrations by node name or UUID.
func (s *Store) NodeServices(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeServices, error) {
	done, idx, node, services, err := s.nodeServices(ws, nodeNameOrID, entMeta, peerName, false)
	if done || err != nil {
		return idx, nil, err
	}

	// Initialize the node services struct
	ns := &structs.NodeServices{
		Node:     node,
		Services: make(map[string]*structs.NodeService),
	}

	if services != nil {
		// Add all of the services to the map.
		for service := services.Next(); service != nil; service = services.Next() {
			svc := service.(*structs.ServiceNode).ToNodeService()
			ns.Services[svc.ID] = svc
		}
	}

	return idx, ns, nil
}

// NodeServices is used to query service registrations by node name or UUID.
func (s *Store) NodeServiceList(ws memdb.WatchSet, nodeNameOrID string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.NodeServiceList, error) {
	done, idx, node, services, err := s.nodeServices(ws, nodeNameOrID, entMeta, peerName, true)
	if done || err != nil {
		return idx, nil, err
	}

	if idx == 0 {
		return 0, nil, nil
	}

	// Initialize the node services struct
	ns := &structs.NodeServiceList{
		Node: node,
	}

	if services != nil {
		// Add all of the services to the map.
		for service := services.Next(); service != nil; service = services.Next() {
			svc := service.(*structs.ServiceNode).ToNodeService()
			ns.Services = append(ns.Services, svc)
		}
	}

	return idx, ns, nil
}

// DeleteService is used to delete a given service associated with a node.
func (s *Store) DeleteService(idx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	// Call the service deletion
	if err := s.deleteServiceTxn(tx, idx, nodeName, serviceID, entMeta, peerName); err != nil {
		return err
	}

	return tx.Commit()
}

// deleteServiceCASTxn is used to try doing a service delete operation with a given
// raft index. If the CAS index specified is not equal to the last observed index for
// the given service, then the call is a noop, otherwise a normal delete is invoked.
func (s *Store) deleteServiceCASTxn(tx WriteTxn, idx, cidx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) (bool, error) {
	// Look up the service.
	service, err := getNodeServiceTxn(tx, nil, nodeName, serviceID, entMeta, peerName)
	if err != nil {
		return false, fmt.Errorf("service lookup failed: %s", err)
	}
	if service == nil {
		return false, nil
	}

	// If the existing index does not match the provided CAS
	// index arg, then we shouldn't update anything and can safely
	// return early here.
	if service.ModifyIndex != cidx {
		return false, nil
	}

	// Call the actual deletion if the above passed.
	if err := s.deleteServiceTxn(tx, idx, nodeName, serviceID, entMeta, peerName); err != nil {
		return false, err
	}

	return true, nil
}

// deleteServiceTxn is the inner method called to remove a service
// registration within an existing transaction.
func (s *Store) deleteServiceTxn(tx WriteTxn, idx uint64, nodeName, serviceID string, entMeta *acl.EnterpriseMeta, peerName string) error {
	// TODO: pass non-pointer type for ent meta
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	service, err := tx.First(tableServices, indexID,
		NodeServiceQuery{
			EnterpriseMeta: *entMeta,
			Node:           nodeName,
			Service:        serviceID,
			PeerName:       peerName,
		})
	if err != nil {
		return fmt.Errorf("failed service lookup: %s", err)
	}
	if service == nil {
		return nil
	}

	// Delete any checks associated with the service. This will invalidate
	// sessions as necessary.
	nsq := NodeServiceQuery{
		Node:           nodeName,
		Service:        serviceID,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	checks, err := tx.Get(tableChecks, indexNodeService, nsq)
	if err != nil {
		return fmt.Errorf("failed service check lookup: %s", err)
	}
	var deleteChecks []*structs.HealthCheck
	for check := checks.Next(); check != nil; check = checks.Next() {
		deleteChecks = append(deleteChecks, check.(*structs.HealthCheck))
	}

	// Do the delete in a separate loop so we don't trash the iterator.
	for _, check := range deleteChecks {
		if err := s.deleteCheckTxn(tx, idx, nodeName, check.CheckID, &check.EnterpriseMeta, check.PeerName); err != nil {
			return err
		}
	}

	// Update the index.
	if err := catalogUpdateCheckIndexes(tx, idx, entMeta, peerName); err != nil {
		return err
	}

	// Delete the service and update the index
	if err := tx.Delete(tableServices, service); err != nil {
		return fmt.Errorf("failed deleting service: %s", err)
	}

	svc := service.(*structs.ServiceNode)
	if err := catalogUpdateServicesIndexes(tx, idx, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating services indexes: %w", err)
	}
	if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating service-kind indexes: %w", err)
	}
	// Update the node indexes as the service information is included in node catalog queries.
	if err := catalogUpdateNodesIndexes(tx, idx, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating nodes indexes: %w", err)
	}
	if err := catalogUpdateNodeIndexes(tx, idx, nodeName, entMeta, svc.PeerName); err != nil {
		return fmt.Errorf("failed updating node indexes: %w", err)
	}

	psn := svc.CompoundServiceName()

	q := Query{
		Value:          svc.ServiceName,
		EnterpriseMeta: *entMeta,
		PeerName:       svc.PeerName,
	}
	if remainingService, err := tx.First(tableServices, indexService, q); err == nil {
		if remainingService != nil {
			// We have at least one remaining service, update the index
			if err := catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, entMeta, svc.PeerName); err != nil {
				return err
			}
		} else {
			// There are no more service instances, cleanup the service.<serviceName> index
			_, serviceIndex, err := catalogServiceMaxIndex(tx, svc.ServiceName, entMeta, svc.PeerName)
			if err == nil && serviceIndex != nil {
				// we found service.<serviceName> index, garbage collect it
				if err := tx.Delete(tableIndex, serviceIndex); err != nil {
					return fmt.Errorf("[FAILED] deleting serviceIndex %s: %s", svc.ServiceName, err)
				}
			}

			if err := catalogUpdateServiceExtinctionIndex(tx, idx, entMeta, svc.PeerName); err != nil {
				return err
			}
			if err := freeServiceVirtualIP(tx, idx, psn, nil); err != nil {
				return fmt.Errorf("failed to clean up virtual IP for %q: %v", psn.String(), err)
			}

			if svc.PeerName == "" {
				if err := cleanupKindServiceName(tx, idx, psn.ServiceName, svc.ServiceKind); err != nil {
					return fmt.Errorf("failed to persist service name: %v", err)
				}
			}
		}
	} else {
		return fmt.Errorf("Could not find any service %s: %s", svc.ServiceName, err)
	}

	// Cleanup ConnectEnabled for this service if none exist.
	if svc.PeerName == "" && (svc.ServiceKind == structs.ServiceKindConnectProxy || svc.ServiceConnect.Native) {
		service := svc.ServiceName
		if svc.ServiceKind == structs.ServiceKindConnectProxy {
			service = svc.ServiceProxy.DestinationServiceName
		}
		sn := structs.ServiceName{Name: service, EnterpriseMeta: svc.EnterpriseMeta}
		connectEnabled, err := serviceHasConnectEnabledInstances(tx, sn.Name, &sn.EnterpriseMeta)
		if err != nil {
			return fmt.Errorf("failed to search for connect instances for service %q: %w", sn.Name, err)
		}
		if !connectEnabled {
			if err := cleanupKindServiceName(tx, idx, sn, structs.ServiceKindConnectEnabled); err != nil {
				return fmt.Errorf("failed to cleanup connect-enabled service name: %v", err)
			}
			// we need to do this if the proxy is deleted after the service itself
			// as the guard after this might not be 1-1 between proxy and service
			// names.
			if err := cleanupGatewayWildcards(tx, idx, sn, false); err != nil {
				return fmt.Errorf("failed to clean up gateway-service associations for %q: %v", psn.String(), err)
			}
		}
	}

	if svc.PeerName == "" {
		sn := structs.ServiceName{Name: svc.ServiceName, EnterpriseMeta: svc.EnterpriseMeta}
		if err := cleanupGatewayWildcards(tx, idx, sn, false); err != nil {
			return fmt.Errorf("failed to clean up gateway-service associations for %q: %v", psn.String(), err)
		}
	}

	return nil
}

// freeServiceVirtualIP is used to free a virtual IP for a service after the last instance
// is removed.
func freeServiceVirtualIP(
	tx WriteTxn,
	idx uint64,
	psn structs.PeeredServiceName,
	excludeGateway *structs.ServiceName,
) error {
	supported, err := virtualIPsSupported(tx, nil)
	if err != nil {
		return err
	}
	if !supported {
		return nil
	}

	// Don't deregister the virtual IP if at least one instance of this service still exists.
	q := Query{
		Value:          psn.ServiceName.Name,
		EnterpriseMeta: psn.ServiceName.EnterpriseMeta,
		PeerName:       psn.Peer,
	}
	if remainingService, err := tx.First(tableServices, indexService, q); err == nil {
		if remainingService != nil {
			return nil
		}
	} else {
		return fmt.Errorf("failed service lookup for %q: %s", psn.ServiceName.Name, err)
	}

	// Don't deregister the virtual IP if at least one resolver/router/splitter config entry still
	// references this service.
	configEntryVIPKinds := []string{
		structs.ServiceResolver,
		structs.ServiceRouter,
		structs.ServiceSplitter,
		structs.ServiceDefaults,
		structs.ServiceIntentions,
	}
	for _, kind := range configEntryVIPKinds {
		_, entry, err := configEntryTxn(tx, nil, kind, psn.ServiceName.Name, &psn.ServiceName.EnterpriseMeta)
		if err != nil {
			return fmt.Errorf("failed config entry lookup for %s/%s: %s", kind, psn.ServiceName.Name, err)
		}
		if entry != nil {
			return nil
		}
	}

	// Don't deregister the virtual IP if at least one terminating gateway still references this service.
	termGatewaySupported, err := terminatingGatewayVirtualIPsSupported(tx, nil)
	if err != nil {
		return err
	}
	if termGatewaySupported {
		svcGateways, err := tx.Get(tableGatewayServices, indexService, psn.ServiceName)
		if err != nil {
			return fmt.Errorf("failed gateway lookup for %q: %s", psn.ServiceName.Name, err)
		}

		for service := svcGateways.Next(); service != nil; service = svcGateways.Next() {
			if svc, ok := service.(*structs.GatewayService); ok && svc != nil {
				ignoreGateway := excludeGateway == nil || !svc.Gateway.Matches(*excludeGateway)
				if ignoreGateway && svc.GatewayKind == structs.ServiceKindTerminatingGateway {
					return nil
				}
			}
		}
	}

	serviceVIP, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return fmt.Errorf("failed service virtual IP lookup: %s", err)
	}
	// Service has no virtual IP assigned, nothing to do.
	if serviceVIP == nil {
		return nil
	}

	// Delete the service virtual IP and add it to the freed IPs list.
	if err := tx.Delete(tableServiceVirtualIPs, serviceVIP); err != nil {
		return fmt.Errorf("failed updating freed virtual IP table: %v", err)
	}

	newEntry := FreeVirtualIP{IP: serviceVIP.(ServiceVirtualIP).IP}
	if err := tx.Insert(tableFreeVirtualIPs, newEntry); err != nil {
		return fmt.Errorf("failed updating freed virtual IP table: %v", err)
	}

	if err := updateVirtualIPMaxIndexes(tx, idx, psn.ServiceName.PartitionOrDefault(), psn.Peer); err != nil {
		return err
	}

	return nil
}

// EnsureCheck is used to store a check registration in the db.
func (s *Store) EnsureCheck(idx uint64, hc *structs.HealthCheck) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	// Call the check registration
	if err := s.ensureCheckTxn(tx, idx, false, hc); err != nil {
		return err
	}

	return tx.Commit()
}

// updateAllServiceIndexesOfNode updates the Raft index of all the services associated with this node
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
		return fmt.Errorf("failed updating services for node %s: %s", nodeID, err)
	}
	for service := services.Next(); service != nil; service = services.Next() {
		svc := service.(*structs.ServiceNode)
		if err := catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
		if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
			return err
		}
	}
	return nil
}

// ensureCheckCASTxn updates a check only if the existing index matches the given index.
// Returns a bool indicating if a write happened and any error.
func (s *Store) ensureCheckCASTxn(tx WriteTxn, idx uint64, hc *structs.HealthCheck) (bool, error) {
	// Retrieve the existing entry.
	_, existing, err := getNodeCheckTxn(tx, hc.Node, hc.CheckID, &hc.EnterpriseMeta, hc.PeerName)
	if err != nil {
		return false, fmt.Errorf("failed health check lookup: %s", err)
	}

	// Check if the we should do the set. A ModifyIndex of 0 means that
	// we are doing a set-if-not-exists.
	if hc.ModifyIndex == 0 && existing != nil {
		return false, nil
	}
	if hc.ModifyIndex != 0 && existing == nil {
		return false, nil
	}
	if existing != nil && hc.ModifyIndex != 0 && hc.ModifyIndex != existing.ModifyIndex {
		return false, nil
	}

	// Perform the update.
	if err := s.ensureCheckTxn(tx, idx, false, hc); err != nil {
		return false, err
	}

	return true, nil
}

// ensureCheckTxn is used as the inner method to handle inserting
// a health check into the state store. It ensures safety against inserting
// checks with no matching node or service.
func (s *Store) ensureCheckTxn(tx WriteTxn, idx uint64, preserveIndexes bool, hc *structs.HealthCheck) error {
	// Check if we have an existing health check
	existing, err := tx.First(tableChecks, indexID, NodeCheckQuery{
		EnterpriseMeta: hc.EnterpriseMeta,
		Node:           hc.Node,
		CheckID:        string(hc.CheckID),
		PeerName:       hc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed health check lookup: %s", err)
	}

	// Set the indexes
	if existing != nil {
		existingCheck := existing.(*structs.HealthCheck)
		hc.CreateIndex = existingCheck.CreateIndex
		hc.ModifyIndex = existingCheck.ModifyIndex
	} else if !preserveIndexes {
		hc.CreateIndex = idx
	}

	// Use the default check status if none was provided
	if hc.Status == "" {
		hc.Status = api.HealthCritical
	}

	// Get the node
	node, err := tx.First(tableNodes, indexID, Query{
		Value:          hc.Node,
		EnterpriseMeta: hc.EnterpriseMeta,
		PeerName:       hc.PeerName,
	})
	if err != nil {
		return fmt.Errorf("failed node lookup: %s", err)
	}
	if node == nil {
		return ErrMissingNode
	}

	modified := true
	// If the check is associated with a service, check that we have
	// a registration for the service.
	if hc.ServiceID != "" {
		service, err := tx.First(tableServices, indexID, NodeServiceQuery{
			EnterpriseMeta: hc.EnterpriseMeta,
			Node:           hc.Node,
			Service:        hc.ServiceID,
			PeerName:       hc.PeerName,
		})
		if err != nil {
			return fmt.Errorf("failed service lookup: %s", err)
		}
		if service == nil {
			return ErrMissingService
		}

		// Copy in the service name and tags
		svc := service.(*structs.ServiceNode)
		hc.ServiceName = svc.ServiceName
		hc.ServiceTags = svc.ServiceTags
		if existing != nil && existing.(*structs.HealthCheck).IsSame(hc) {
			modified = false
		} else {
			if err = catalogUpdateServiceIndexes(tx, idx, svc.ServiceName, &svc.EnterpriseMeta, svc.PeerName); err != nil {
				return err
			}
			if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
				return err
			}
		}
	} else {
		if existing != nil && existing.(*structs.HealthCheck).IsSame(hc) {
			modified = false
		} else {
			// Since the check has been modified, it impacts all services of node
			// Update the status for all the services associated with this node
			err = updateAllServiceIndexesOfNode(tx, idx, hc.Node, &hc.EnterpriseMeta, hc.PeerName)
			if err != nil {
				return err
			}
		}
	}

	// Delete any sessions for this check if the health is critical.
	if hc.Status == api.HealthCritical && hc.PeerName == "" {
		sessions, err := checkSessionsTxn(tx, hc)
		if err != nil {
			return err
		}

		// Delete the session in a separate loop so we don't trash the
		// iterator.
		for _, sess := range sessions {
			if err := s.deleteSessionTxn(tx, idx, sess.Session, &sess.EnterpriseMeta); err != nil {
				return fmt.Errorf("failed deleting session: %s", err)
			}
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

// NodeCheck is used to retrieve a specific check associated with the given
// node.
func (s *Store) NodeCheck(nodeName string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.HealthCheck, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return getNodeCheckTxn(tx, nodeName, checkID, entMeta, peerName)
}

// nodeCheckTxn is used as the inner method to handle reading a health check
// from the state store.
func getNodeCheckTxn(tx ReadTxn, nodeName string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) (uint64, *structs.HealthCheck, error) {
	// Get the table index.
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)

	// TODO: accept non-pointer value
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Return the check.
	check, err := tx.First(tableChecks, indexID,
		NodeCheckQuery{
			EnterpriseMeta: *entMeta,
			Node:           nodeName,
			CheckID:        string(checkID),
			PeerName:       peerName,
		})
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %s", err)
	}

	if check != nil {
		return idx, check.(*structs.HealthCheck), nil
	}
	return idx, nil, nil
}

// NodeChecks is used to retrieve checks associated with the
// given node from the state store.
func (s *Store) NodeChecks(ws memdb.WatchSet, nodeName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Get the table index.
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)

	// Return the checks.
	iter, err := catalogListChecksByNode(tx, Query{
		Value:          nodeName,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	var results structs.HealthChecks
	for check := iter.Next(); check != nil; check = iter.Next() {
		results = append(results, check.(*structs.HealthCheck))
	}
	return idx, results, nil
}

// ServiceChecks is used to get all checks associated with a
// given service ID. The query is performed against a service
// _name_ instead of a service ID.
func (s *Store) ServiceChecks(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// Get the table index.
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
		return 0, nil, fmt.Errorf("failed check lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	var results structs.HealthChecks
	for check := iter.Next(); check != nil; check = iter.Next() {
		results = append(results, check.(*structs.HealthCheck))
	}
	return idx, results, nil
}

// ServiceChecksByNodeMeta is used to get all checks associated with a
// given service ID, filtered by the given node metadata values. The query
// is performed against a service _name_ instead of a service ID.
func (s *Store) ServiceChecksByNodeMeta(ws memdb.WatchSet, serviceName string, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// Get the table index.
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
		return 0, nil, fmt.Errorf("failed check lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	return parseChecksByNodeMeta(tx, ws, idx, iter, filters, entMeta, peerName)
}

// ChecksInState is used to query the state store for all checks
// which are in the provided state.
func (s *Store) ChecksInState(ws memdb.WatchSet, state string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx, iter, err := checksInStateTxn(tx, ws, state, entMeta, peerName)
	if err != nil {
		return 0, nil, err
	}

	var results structs.HealthChecks
	for check := iter.Next(); check != nil; check = iter.Next() {
		results = append(results, check.(*structs.HealthCheck))
	}
	return idx, results, nil
}

// ChecksInStateByNodeMeta is used to query the state store for all checks
// which are in the provided state, filtered by the given node metadata values.
func (s *Store) ChecksInStateByNodeMeta(ws memdb.WatchSet, state string, filters map[string]string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.HealthChecks, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx, iter, err := checksInStateTxn(tx, ws, state, entMeta, peerName)
	if err != nil {
		return 0, nil, err
	}

	return parseChecksByNodeMeta(tx, ws, idx, iter, filters, entMeta, peerName)
}

func checksInStateTxn(tx ReadTxn, ws memdb.WatchSet, state string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, memdb.ResultIterator, error) {
	// Get the table index.
	idx := catalogChecksMaxIndex(tx, entMeta, peerName)

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Query all checks if HealthAny is passed, otherwise use the index.
	var iter memdb.ResultIterator
	var err error
	if state == api.HealthAny {
		q := Query{
			EnterpriseMeta: *entMeta,
			PeerName:       peerName,
		}
		iter, err = tx.Get(tableChecks, indexID+"_prefix", q)
	} else {
		q := Query{
			Value:          state,
			EnterpriseMeta: *entMeta,
			PeerName:       peerName,
		}
		iter, err = tx.Get(tableChecks, indexStatus, q)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("failed check lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	return idx, iter, err
}

// parseChecksByNodeMeta is a helper function used to deduplicate some
// repetitive code for returning health checks filtered by node metadata fields.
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

	// We don't want to track an unlimited number of nodes, so we pull a
	// top-level watch to use as a fallback.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %s", err)
	}
	allNodesCh := allNodes.WatchCh()

	// Only take results for nodes that satisfy the node metadata filters.
	var results structs.HealthChecks
	for check := iter.Next(); check != nil; check = iter.Next() {
		healthCheck := check.(*structs.HealthCheck)
		watchCh, node, err := tx.FirstWatch(tableNodes, indexID, Query{
			Value:          healthCheck.Node,
			EnterpriseMeta: healthCheck.EnterpriseMeta,
			PeerName:       healthCheck.PeerName,
		})
		if err != nil {
			return 0, nil, fmt.Errorf("failed node lookup: %s", err)
		}
		if node == nil {
			return 0, nil, ErrMissingNode
		}

		// Add even the filtered nodes so we wake up if the node metadata
		// changes.
		ws.AddWithLimit(watchLimit, watchCh, allNodesCh)
		if structs.SatisfiesMetaFilters(node.(*structs.Node).Meta, filters) {
			results = append(results, healthCheck)
		}
	}
	return idx, results, nil
}

// DeleteCheck is used to delete a health check registration.
func (s *Store) DeleteCheck(idx uint64, node string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	// Call the check deletion
	if err := s.deleteCheckTxn(tx, idx, node, checkID, entMeta, peerName); err != nil {
		return err
	}

	return tx.Commit()
}

// deleteCheckCASTxn is used to try doing a check delete operation with a given
// raft index. If the CAS index specified is not equal to the last observed index for
// the given check, then the call is a noop, otherwise a normal check delete is invoked.
func (s *Store) deleteCheckCASTxn(
	tx WriteTxn,
	idx, cidx uint64,
	node string,
	checkID types.CheckID,
	entMeta *acl.EnterpriseMeta,
	peerName string,
) (bool, error) {
	// Try to retrieve the existing health check.
	_, hc, err := getNodeCheckTxn(tx, node, checkID, entMeta, peerName)
	if err != nil {
		return false, fmt.Errorf("check lookup failed: %s", err)
	}
	if hc == nil {
		return false, nil
	}

	// If the existing index does not match the provided CAS
	// index arg, then we shouldn't update anything and can safely
	// return early here.
	if hc.ModifyIndex != cidx {
		return false, nil
	}

	// Call the actual deletion if the above passed.
	if err := s.deleteCheckTxn(tx, idx, node, checkID, entMeta, peerName); err != nil {
		return false, err
	}

	return true, nil
}

// NodeServiceQuery is a type used to query the checks table.
type NodeServiceQuery struct {
	Node     string
	Service  string
	PeerName string
	acl.EnterpriseMeta
}

func (q NodeServiceQuery) PeerOrEmpty() string {
	return q.PeerName
}

// NamespaceOrDefault exists because structs.EnterpriseMeta uses a pointer
// receiver for this method. Remove once that is fixed.
func (q NodeServiceQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault exists because structs.EnterpriseMeta uses a pointer
// receiver for this method. Remove once that is fixed.
func (q NodeServiceQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// deleteCheckTxn is the inner method used to call a health
// check deletion within an existing transaction.
func (s *Store) deleteCheckTxn(tx WriteTxn, idx uint64, node string, checkID types.CheckID, entMeta *acl.EnterpriseMeta, peerName string) error {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// Try to retrieve the existing health check.
	hc, err := tx.First(tableChecks, indexID,
		NodeCheckQuery{
			EnterpriseMeta: *entMeta,
			Node:           node,
			CheckID:        string(checkID),
			PeerName:       peerName,
		})
	if err != nil {
		return fmt.Errorf("check lookup failed: %s", err)
	}
	if hc == nil {
		return nil
	}
	existing := hc.(*structs.HealthCheck)
	if existing != nil {
		// When no service is linked to this service, update all services of node
		if existing.ServiceID != "" {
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
				return fmt.Errorf("failed retrieving service from state store: %v", err)
			}

			svc := svcRaw.(*structs.ServiceNode)
			if err := catalogUpdateServiceKindIndexes(tx, idx, svc.ServiceKind, &svc.EnterpriseMeta, svc.PeerName); err != nil {
				return err
			}
		} else {
			if err := updateAllServiceIndexesOfNode(tx, idx, existing.Node, &existing.EnterpriseMeta, existing.PeerName); err != nil {
				return fmt.Errorf("Failed to update services linked to deleted healthcheck: %s", err)
			}
			if err := catalogUpdateServicesIndexes(tx, idx, entMeta, existing.PeerName); err != nil {
				return err
			}
		}
	}

	// Delete the check from the DB and update the index.
	if err := tx.Delete(tableChecks, hc); err != nil {
		return fmt.Errorf("failed removing check: %s", err)
	}

	if err := catalogUpdateCheckIndexes(tx, idx, entMeta, peerName); err != nil {
		return err
	}

	if peerName == "" {
		// Delete any sessions for this check.
		sessions, err := checkSessionsTxn(tx, existing)
		if err != nil {
			return err
		}

		// Do the delete in a separate loop so we don't trash the iterator.
		for _, sess := range sessions {
			if err := s.deleteSessionTxn(tx, idx, sess.Session, &sess.EnterpriseMeta); err != nil {
				return fmt.Errorf("failed deleting session: %s", err)
			}
		}
	}

	return nil
}

// CombinedCheckServiceNodes is used to query all nodes and checks for both typical and Connect endpoints of a service
func (s *Store) CombinedCheckServiceNodes(ws memdb.WatchSet, service structs.ServiceName, peerName string) (uint64, structs.CheckServiceNodes, error) {
	var (
		resp   structs.CheckServiceNodes
		maxIdx uint64
	)
	idx, csn, err := s.CheckServiceNodes(ws, service.Name, &service.EnterpriseMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get downstream nodes for %q: %v", service, err)
	}
	if idx > maxIdx {
		maxIdx = idx
	}
	resp = append(resp, csn...)
	idx, csn, err = s.CheckConnectServiceNodes(ws, service.Name, &service.EnterpriseMeta, peerName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to get downstream connect nodes for %q: %v", service, err)
	}
	if idx > maxIdx {
		maxIdx = idx
	}
	resp = append(resp, csn...)

	return maxIdx, resp, nil
}

// CheckServiceNodes is used to query all nodes and checks for a given service.
func (s *Store) CheckServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	return s.checkServiceNodes(ws, serviceName, false, entMeta, peerName)
}

// CheckConnectServiceNodes is used to query all nodes and checks for Connect
// compatible endpoints for a given service.
func (s *Store) CheckConnectServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	return s.checkServiceNodes(ws, serviceName, true, entMeta, peerName)
}

// CheckIngressServiceNodes is used to query all nodes and checks for ingress
// endpoints for a given service.
func (s *Store) CheckIngressServiceNodes(ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	maxIdx, nodes, err := serviceGatewayNodes(tx, ws, serviceName, structs.ServiceKindIngressGateway, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway nodes lookup: %v", err)
	}

	// TODO(ingress) : Deal with incorporating index from mapping table
	// Watch for index changes to the gateway nodes
	idx, chans := maxIndexAndWatchChsForServiceNodes(tx, nodes, false)
	for _, ch := range chans {
		ws.Add(ch)
	}
	maxIdx = lib.MaxUint64(maxIdx, idx)

	// TODO(ingress): Test namespace functionality here
	// De-dup services to lookup
	names := make(map[structs.ServiceName]struct{})
	for _, n := range nodes {
		names[n.CompoundServiceName().ServiceName] = struct{}{}
	}

	var results structs.CheckServiceNodes
	for sn := range names {
		idx, n, err := checkServiceNodesTxn(tx, ws, sn.Name, false, &sn.EnterpriseMeta, structs.DefaultPeerKeyword)
		if err != nil {
			return 0, nil, err
		}
		maxIdx = lib.MaxUint64(maxIdx, idx)
		results = append(results, n...)
	}
	return maxIdx, results, nil
}

func (s *Store) checkServiceNodes(ws memdb.WatchSet, serviceName string, connect bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return checkServiceNodesTxn(tx, ws, serviceName, connect, entMeta, peerName)
}

func checkServiceNodesTxn(tx ReadTxn, ws memdb.WatchSet, serviceName string, connect bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	index := indexService
	if connect {
		index = indexConnect
	}

	// TODO: accept non-pointer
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
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}
	// Note we decide if we want to watch this iterator or not down below. We need
	// to see if it returned anything first.

	// Return the results.
	var results structs.ServiceNodes

	// For connect queries we need a list of any proxy service names in the result
	// set. Rather than have different code path for connect and non-connect, we
	// use the same one in both cases. For non-empty non-connect results,
	// serviceNames will always have exactly one element which is the same as
	// serviceName. For Connect there might be multiple different service names -
	// one for each service name a proxy is registered under, and the target
	// service name IFF there is at least one Connect-native instance of that
	// service. Either way there is usually only one distinct name if proxies are
	// named consistently but could be multiple.
	serviceNames := make(map[structs.ServiceName]struct{}, 2)
	for service := iter.Next(); service != nil; service = iter.Next() {
		sn := service.(*structs.ServiceNode)
		results = append(results, sn)

		name := structs.NewServiceName(sn.ServiceName, &sn.EnterpriseMeta)
		serviceNames[name] = struct{}{}
	}

	// If we are querying for Connect nodes, the associated proxy might be a terminating-gateway.
	// Gateways are tracked in a separate table, and we append them to the result set.
	// We append rather than replace since it allows users to migrate a service
	// to the mesh with a mix of sidecars and gateways until all its instances have a sidecar.
	var idx uint64
	if connect && peerName == "" {
		// Look up gateway nodes associated with the service
		// TODO(peering): we'll have to do something here
		gwIdx, nodes, gwErr := serviceGatewayNodes(tx, ws, serviceName, structs.ServiceKindTerminatingGateway, entMeta)
		if gwErr != nil {
			return 0, nil, fmt.Errorf("failed gateway nodes lookup: %w", gwErr)
		}
		idx = lib.MaxUint64(idx, gwIdx)
		for i := 0; i < len(nodes); i++ {
			results = append(results, nodes[i])

			name := structs.NewServiceName(nodes[i].ServiceName, &nodes[i].EnterpriseMeta)
			serviceNames[name] = struct{}{}
		}
	}

	// watchOptimized tracks if we meet the necessary condition to optimize
	// WatchSet size. That is that every service name represented in the result
	// set must have a service-specific index we can watch instead of many radix
	// nodes for all the actual nodes touched. This saves us watching potentially
	// thousands of watch chans for large services which may need many goroutines.
	// It also avoids the performance cliff that is hit when watchLimit is hit
	// (~682 service instances). See
	// https://github.com/hashicorp/consul/issues/4984
	watchOptimized := false
	if len(serviceNames) > 0 {
		// Assume optimization will work since it really should at this point. For
		// safety we'll sanity check this below for each service name.
		watchOptimized = true

		// Fetch indexes for all names services in result set.
		for n := range serviceNames {
			// We know service values should exist since the serviceNames map is only
			// populated if there is at least one result above. so serviceExists arg
			// below is always true.
			svcIdx, svcCh := maxIndexAndWatchChForService(tx, n.Name, true, true, &n.EnterpriseMeta, peerName)
			// Take the max index represented
			idx = lib.MaxUint64(idx, svcIdx)
			if svcCh != nil {
				// Watch the service-specific index for changes in liu of all iradix nodes
				// for checks etc.
				ws.Add(svcCh)
			} else {
				// Nil svcCh shouldn't really happen since all existent services should
				// have a service-specific index but just in case it does due to a bug,
				// fall back to the more expensive old way of watching every radix node
				// we touch.
				watchOptimized = false
			}
		}
	} else {
		// If we have no results, we should use the index of the last service
		// extinction event so we don't go backwards when services deregister. We
		// use target serviceName here but it actually doesn't matter. No chan will
		// be returned as we can't use the optimization in this case (and don't need
		// to as there is only one chan to watch anyway).
		svcIdx, _ := maxIndexAndWatchChForService(tx, serviceName, false, true, entMeta, peerName)
		idx = lib.MaxUint64(idx, svcIdx)
	}

	// Create a nil watchset to pass below, we'll only pass the real one if we
	// need to. Nil watchers are safe/allowed and saves some allocation too.
	var fallbackWS memdb.WatchSet
	if !watchOptimized {
		// We weren't able to use the optimization of watching only service indexes
		// for some reason. That means we need to fallback to watching everything we
		// touch in the DB as normal. We plumb the caller's watchset through (note
		// it's a map so this is a by-reference assignment.)
		fallbackWS = ws
		// We also need to watch the iterator from earlier too.
		fallbackWS.Add(iter.WatchCh())
	} else if connect {
		// If this is a connect query then there is a subtlety to watch out for.
		// In addition to watching the proxy service indexes for changes above, we
		// need to still keep an eye on the connect service index in case a new
		// proxy with a new name registers - we are only watching proxy service
		// names we know about above so we'd miss that otherwise. Thankfully this
		// is only ever one extra chan to watch and will catch any changes to
		// proxy registrations for this target service.
		ws.Add(iter.WatchCh())
	}

	return parseCheckServiceNodes(tx, fallbackWS, idx, results, entMeta, peerName, err)
}

// CheckServiceTagNodes is used to query all nodes and checks for a given
// service, filtering out services that don't contain the given tag.
func (s *Store) CheckServiceTagNodes(ws memdb.WatchSet, serviceName string, tags []string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// TODO: accept non-pointer value
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	q := Query{Value: serviceName, EnterpriseMeta: *entMeta, PeerName: peerName}
	iter, err := tx.Get(tableServices, indexService, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	// Return the results, filtering by tag.
	serviceExists := false
	var results structs.ServiceNodes
	for service := iter.Next(); service != nil; service = iter.Next() {
		svc := service.(*structs.ServiceNode)
		serviceExists = true
		if !serviceTagsFilter(svc, tags) {
			results = append(results, svc)
		}
	}

	// Get the table index.
	idx := maxIndexForService(tx, serviceName, serviceExists, true, entMeta, peerName)
	return parseCheckServiceNodes(tx, ws, idx, results, entMeta, peerName, err)
}

// GatewayServices is used to query all services associated with a gateway
func (s *Store) GatewayServices(ws memdb.WatchSet, gateway string, entMeta *acl.EnterpriseMeta) (uint64, structs.GatewayServices, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	iter, err := tx.Get(tableGatewayServices, indexGateway, structs.NewServiceName(gateway, entMeta))
	if err != nil {
		return 0, nil, fmt.Errorf("failed gateway services lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	maxIdx, results, err := collectGatewayServices(tx, ws, iter)
	if err != nil {
		return 0, nil, err
	}
	idx := maxIndexTxn(tx, tableGatewayServices)

	return lib.MaxUint64(maxIdx, idx), results, nil
}

// TODO: Find a way to consolidate this with CheckIngressServiceNodes
// ServiceGateways is used to query all gateways associated with a service
func (s *Store) ServiceGateways(ws memdb.WatchSet, service string, kind structs.ServiceKind, entMeta acl.EnterpriseMeta) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	// tableGatewayServices is not peer-aware, and the existence of TG/IG gateways is scrubbed during peer replication.
	maxIdx, nodes, err := serviceGatewayNodes(tx, ws, service, kind, &entMeta)

	// Watch for index changes to the gateway nodes
	idx, chans := maxIndexAndWatchChsForServiceNodes(tx, nodes, false)
	for _, ch := range chans {
		ws.Add(ch)
	}
	maxIdx = lib.MaxUint64(maxIdx, idx)

	return parseCheckServiceNodes(tx, ws, maxIdx, nodes, &entMeta, structs.DefaultPeerKeyword, err)
}

func (s *Store) VirtualIPForService(psn structs.PeeredServiceName) (string, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	vip, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return "", fmt.Errorf("failed service virtual IP lookup: %s", err)
	}
	if vip == nil {
		return "", nil
	}

	entry := asType[ServiceVirtualIP](vip)
	return entry.IPWithOffset()
}

func (s *Store) ServiceVirtualIPs() (uint64, []ServiceVirtualIP, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return servicesVirtualIPsTxn(tx, nil)
}

func servicesVirtualIPsTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, []ServiceVirtualIP, error) {
	iter, err := tx.Get(tableServiceVirtualIPs, indexID)
	if err != nil {
		return 0, nil, err
	}
	ws.Add(iter.WatchCh())

	var vips []ServiceVirtualIP
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		vip := raw.(ServiceVirtualIP)
		vips = append(vips, vip)
	}

	idx := maxIndexWatchTxn(tx, nil, tableServiceVirtualIPs)

	return idx, vips, nil
}

func (s *Store) ServiceManualVIPs(psn structs.PeeredServiceName) (*ServiceVirtualIP, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return serviceVIPsTxn(tx, psn)
}

func serviceVIPsTxn(tx ReadTxn, psn structs.PeeredServiceName) (*ServiceVirtualIP, error) {
	vip, err := tx.First(tableServiceVirtualIPs, indexID, psn)
	if err != nil {
		return nil, fmt.Errorf("failed service virtual IP lookup: %s", err)
	}
	if vip == nil {
		return nil, nil
	}

	entry := vip.(ServiceVirtualIP)
	return &entry, nil
}

// VirtualIPsForAllImportedServices returns a slice of ServiceVirtualIP for all
// VirtualIP-assignable services that have been imported by the partition represented in entMeta.
// Namespace is ignored.
func (s *Store) VirtualIPsForAllImportedServices(ws memdb.WatchSet, entMeta acl.EnterpriseMeta) (uint64, []ServiceVirtualIP, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	q := Query{
		EnterpriseMeta: entMeta,
		// Wildcard peername is used by prefix index to fetch all remote peers for a partition.
		PeerName: "*",
	}
	iter, err := tx.Get(tableServiceVirtualIPs, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service virtual IP lookup: %s", err)
	}
	ws.Add(iter.WatchCh())

	idx := maxIndexTxn(tx, partitionedIndexEntryName(tableServiceVirtualIPs+".imported", entMeta.PartitionOrDefault()))

	var vips []ServiceVirtualIP
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		vip := raw.(ServiceVirtualIP)
		vips = append(vips, vip)
	}

	return idx, vips, nil
}

func (s *Store) ServiceNamesOfKind(ws memdb.WatchSet, kind structs.ServiceKind) (uint64, []*KindServiceName, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	wildcardMeta := structs.WildcardEnterpriseMetaInPartition(structs.WildcardSpecifier)
	return serviceNamesOfKindTxn(tx, ws, kind, *wildcardMeta)
}

func serviceNamesOfKindTxn(tx ReadTxn, ws memdb.WatchSet, kind structs.ServiceKind, entMeta acl.EnterpriseMeta) (uint64, []*KindServiceName, error) {
	iter, err := tx.Get(tableKindServiceNames, indexKind, Query{Value: string(kind), EnterpriseMeta: entMeta})
	if err != nil {
		return 0, nil, err
	}

	// TODO(peering): Maybe delete this watch and rely on the max idx tables below, to avoid waking up on unrelated changes
	ws.Add(iter.WatchCh())

	var names []*KindServiceName
	for name := iter.Next(); name != nil; name = iter.Next() {
		ksn := name.(*KindServiceName)
		names = append(names, ksn)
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

// parseCheckServiceNodes is used to parse through a given set of services,
// and query for an associated node and a set of checks. This is the inner
// method used to return a rich set of results from a more simple query.
//
// TODO: idx parameter is not used except as a return value. Remove it.
// TODO: err parameter is only used for early return. Remove it and check from the
// caller.
func parseCheckServiceNodes(
	tx ReadTxn, ws memdb.WatchSet, idx uint64,
	services structs.ServiceNodes,
	entMeta *acl.EnterpriseMeta,
	peerName string,
	err error,
) (uint64, structs.CheckServiceNodes, error) {
	if err != nil {
		return 0, nil, err
	}

	// Special-case the zero return value to nil, since this ends up in
	// external APIs.
	if len(services) == 0 {
		return idx, nil, nil
	}

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// We don't want to track an unlimited number of nodes, so we pull a
	// top-level watch to use as a fallback.
	allNodes, err := tx.Get(tableNodes, indexID+"_prefix", Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed nodes lookup: %s", err)
	}
	allNodesCh := allNodes.WatchCh()

	// We need a similar fallback for checks. Since services need the
	// status of node + service-specific checks, we pull in a top-level
	// watch over all checks.
	allChecks, err := tx.Get(tableChecks, indexID+"_prefix", Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed checks lookup: %s", err)
	}
	allChecksCh := allChecks.WatchCh()

	results := make(structs.CheckServiceNodes, 0, len(services))
	for _, sn := range services {
		// Retrieve the node.
		watchCh, n, err := tx.FirstWatch(tableNodes, indexID, Query{
			Value:          sn.Node,
			EnterpriseMeta: sn.EnterpriseMeta,
			PeerName:       sn.PeerName,
		})
		if err != nil {
			return 0, nil, fmt.Errorf("failed node lookup: %s", err)
		}
		ws.AddWithLimit(watchLimit, watchCh, allNodesCh)

		if n == nil {
			return 0, nil, ErrMissingNode
		}
		node := n.(*structs.Node)

		// First add the node-level checks. These always apply to any
		// service on the node.
		var checks structs.HealthChecks
		q := NodeServiceQuery{
			Node:           sn.Node,
			Service:        "", // node checks have no service
			EnterpriseMeta: *sn.EnterpriseMeta.WithWildcardNamespace(),
			PeerName:       sn.PeerName,
		}
		iter, err := tx.Get(tableChecks, indexNodeService, q)
		if err != nil {
			return 0, nil, err
		}
		ws.AddWithLimit(watchLimit, iter.WatchCh(), allChecksCh)
		for check := iter.Next(); check != nil; check = iter.Next() {
			checks = append(checks, check.(*structs.HealthCheck))
		}

		// Now add the service-specific checks.
		q = NodeServiceQuery{
			Node:           sn.Node,
			Service:        sn.ServiceID,
			EnterpriseMeta: sn.EnterpriseMeta,
			PeerName:       sn.PeerName,
		}
		iter, err = tx.Get(tableChecks, indexNodeService, q)
		if err != nil {
			return 0, nil, err
		}
		ws.AddWithLimit(watchLimit, iter.WatchCh(), allChecksCh)
		for check := iter.Next(); check != nil; check = iter.Next() {
			checks = append(checks, check.(*structs.HealthCheck))
		}

		// Append to the results.
		results = append(results, structs.CheckServiceNode{
			Node:    node,
			Service: sn.ToNodeService(),
			Checks:  checks,
		})
	}

	return idx, results, nil
}

// NodeInfo is used to generate a dump of a single node. The dump includes
// all services and checks which are registered against the node.
func (s *Store) NodeInfo(ws memdb.WatchSet, node string, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.NodeDump, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	// Get the table index.
	idx := catalogMaxIndex(tx, entMeta, peerName, true)

	// Query the node by the passed node
	nodes, err := tx.Get(tableNodes, indexID, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed node lookup: %s", err)
	}
	ws.Add(nodes.WatchCh())
	return parseNodes(tx, ws, idx, nodes, entMeta, peerName)
}

// NodeDump is used to generate a dump of all nodes. This call is expensive
// as it has to query every node, service, and check. The response can also
// be quite large since there is currently no filtering applied.
func (s *Store) NodeDump(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.NodeDump, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	// Get the table index.
	idx := catalogMaxIndex(tx, entMeta, peerName, true)

	// Fetch all of the registered nodes
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	nodes, err := tx.Get(tableNodes, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed node lookup: %s", err)
	}
	ws.Add(nodes.WatchCh())
	return parseNodes(tx, ws, idx, nodes, entMeta, peerName)
}

func (s *Store) ServiceDump(ws memdb.WatchSet, kind structs.ServiceKind, useKind bool, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if useKind {
		return serviceDumpKindTxn(tx, ws, kind, entMeta, peerName)
	} else {
		return serviceDumpAllTxn(tx, ws, entMeta, peerName)
	}
}

func serviceDumpAllTxn(tx ReadTxn, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	// Get the table index
	idx := catalogMaxIndexWatch(tx, ws, entMeta, "", true)

	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	services, err := tx.Get(tableServices, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}

	var results structs.ServiceNodes
	for service := services.Next(); service != nil; service = services.Next() {
		sn := service.(*structs.ServiceNode)
		results = append(results, sn)
	}

	return parseCheckServiceNodes(tx, nil, idx, results, entMeta, peerName, err)
}

func serviceDumpKindTxn(tx ReadTxn, ws memdb.WatchSet, kind structs.ServiceKind, entMeta *acl.EnterpriseMeta, peerName string) (uint64, structs.CheckServiceNodes, error) {
	// unlike when we are dumping all services here we only need to watch the kind specific index entry for changing (or nodes, checks)
	// updating any services, nodes or checks will bump the appropriate service kind index so there is no need to watch any of the individual
	// entries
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
		return 0, nil, fmt.Errorf("failed service lookup: %s", err)
	}

	var results structs.ServiceNodes
	for service := services.Next(); service != nil; service = services.Next() {
		sn := service.(*structs.ServiceNode)
		results = append(results, sn)
	}

	return parseCheckServiceNodes(tx, nil, idx, results, entMeta, peerName, err)
}

// parseNodes takes an iterator over a set of nodes and returns a struct
// containing the nodes along with all of their associated services
// and/or health checks.
// TODO(peering): support parsing by peerName
func parseNodes(tx ReadTxn, ws memdb.WatchSet, idx uint64,
	iter memdb.ResultIterator, entMeta *acl.EnterpriseMeta, peerName string,
) (uint64, structs.NodeDump, error) {
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}

	// We don't want to track an unlimited number of services, so we pull a
	// top-level watch to use as a fallback.
	q := Query{
		EnterpriseMeta: *entMeta,
		PeerName:       peerName,
	}
	allServices, err := tx.Get(tableServices, indexID+"_prefix", q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed services lookup: %s", err)
	}
	allServicesCh := allServices.WatchCh()

	// We need a similar fallback for checks.
	allChecks, err := tx.Get(tableChecks, indexID+"_prefix", entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed checks lookup: %s", err)
	}
	allChecksCh := allChecks.WatchCh()

	var results structs.NodeDump
	for n := iter.Next(); n != nil; n = iter.Next() {
		node := n.(*structs.Node)

		// Create the wrapped node
		dump := &structs.NodeInfo{
			ID:              node.ID,
			Node:            node.Node,
			Partition:       node.Partition,
			PeerName:        node.PeerName,
			Address:         node.Address,
			TaggedAddresses: node.TaggedAddresses,
			Meta:            node.Meta,
		}

		// Query the node services
		services, err := catalogServiceListByNode(tx, node.Node, entMeta, node.PeerName, true)
		if err != nil {
			return 0, nil, fmt.Errorf("failed services lookup: %s", err)
		}
		ws.AddWithLimit(watchLimit, services.WatchCh(), allServicesCh)
		for service := services.Next(); service != nil; service = services.Next() {
			ns := service.(*structs.ServiceNode).ToNodeService()
			// If version isn't defined in node meta, set it from the Consul service meta
			if _, ok := dump.Meta[structs.MetaConsulVersion]; !ok && ns.ID == structs.ConsulServiceID && ns.Meta["version"] != "" {
				if dump.Meta == nil {
					dump.Meta = make(map[string]string)
				}
				dump.Meta[structs.MetaConsulVersion] = ns.Meta["version"]
			}
			dump.Services = append(dump.Services, ns)
		}

		// Query the service level checks
		checks, err := catalogListChecksByNode(tx, Query{
			Value:          node.Node,
			EnterpriseMeta: *entMeta,
			PeerName:       node.PeerName,
		})
		if err != nil {
			return 0, nil, fmt.Errorf("failed node lookup: %s", err)
		}
		ws.AddWithLimit(watchLimit, checks.WatchCh(), allChecksCh)
		for check := checks.Next(); check != nil; check = checks.Next() {
			hc := check.(*structs.HealthCheck)
			dump.Checks = append(dump.Checks, hc)
		}

		// Add the result to the slice
		results = append(results, dump)
	}
	return idx, results, nil
}

// checkSessionsTxn returns the IDs of all sessions associated with a health check
func checkSessionsTxn(tx ReadTxn, hc *structs.HealthCheck) ([]*sessionCheck, error) {
	// TODO(peering): what are implications for imported health checks?
	mappings, err := tx.Get(tableSessionChecks, indexNodeCheck, MultiQuery{
		Value:          []string{hc.Node, string(hc.CheckID)},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(hc.PartitionOrDefault()),
	})
	if err != nil {
		return nil, fmt.Errorf("failed session checks lookup: %s", err)
	}

	var sessions []*sessionCheck
	for mapping := mappings.Next(); mapping != nil; mapping = mappings.Next() {
		sessions = append(sessions, mapping.(*sessionCheck))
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
		// A wildcard links the gateway to each service in the namespace.
		if svc.Service.Name == structs.WildcardSpecifier {
			if nsErr := updateGatewayNamespace(tx, idx, svc, entMeta); nsErr != nil {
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
		for _, service := range listener.Services {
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
