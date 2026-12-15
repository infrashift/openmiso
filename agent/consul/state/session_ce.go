// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

func sessionIndexer() indexerSingleWithPrefix[Query, *structs.Session, any] {
	return indexerSingleWithPrefix[Query, *structs.Session, any]{
		readIndex:   indexFromQuery,
		writeIndex:  indexFromSession,
		prefixIndex: prefixIndexFromQuery,
	}
}

func nodeSessionsIndexer() indexerSingle[singleValueID, *structs.Session] {
	return indexerSingle[singleValueID, *structs.Session]{
		readIndex:  indexWithNodePartition(indexFromIDValueLowerCase),
		writeIndex: indexWithNodePartition(indexNodeFromSession),
	}
}

func idCheckIndexer() indexerSingle[*sessionCheck, *sessionCheck] {
	return indexerSingle[*sessionCheck, *sessionCheck]{
		readIndex:  indexFromNodeCheckIDSession,
		writeIndex: indexFromNodeCheckIDSession,
	}
}

func sessionCheckIndexer() indexerSingle[Query, *sessionCheck] {
	return indexerSingle[Query, *sessionCheck]{
		readIndex:  indexFromQuery,
		writeIndex: indexSessionCheckFromSession,
	}
}

func nodeChecksIndexer() indexerSingle[multiValueID, *sessionCheck] {
	return indexerSingle[multiValueID, *sessionCheck]{
		readIndex:  indexWithNamespace(indexFromMultiValueID),
		writeIndex: indexFromNodeCheckID,
	}
}

// indexFromNodeCheckID gives an index key from the node and the check of a
// sessionCheck.
func indexFromNodeCheckID(e *sessionCheck) ([]byte, error) {
	var b indexBuilder
	v := strings.ToLower(e.Node)
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)

	v = strings.ToLower(string(e.CheckID.ID))
	if v == "" {
		return nil, errMissingValueForIndex
	}
	b.String(v)
	addTenancy(&b, e.CheckID.PartitionOrDefault(), e.CheckID.NamespaceOrDefault())

	return b.Bytes(), nil
}

// sessionDeleteWithSession deletes a session and sets the sessions index.
func sessionDeleteWithSession(tx WriteTxn, session *structs.Session, idx uint64) error {
	if err := tx.Delete(tableSessions, session); err != nil {
		return fmt.Errorf("failed deleting session: %w", err)
	}

	err := tx.Insert(tableIndex, &IndexEntry{"sessions", idx})
	if err != nil {
		return fmt.Errorf("failed updating sessions index: %w", err)
	}
	return nil
}

// insertSessionTxn adds a session and a mapping for each of its checks.
// When updateMax is true, the sessions index only goes up.
func insertSessionTxn(tx WriteTxn, session *structs.Session, idx uint64, updateMax, _ bool) error {
	if err := tx.Insert(tableSessions, session); err != nil {
		return err
	}

	for _, checkID := range session.NamespacedCheckIDs() {
		mapping := &sessionCheck{
			Node:           session.Node,
			CheckID:        checkID,
			Session:        session.ID,
			EnterpriseMeta: session.EnterpriseMeta,
		}
		if err := tx.Insert(tableSessionChecks, mapping); err != nil {
			return fmt.Errorf("failed inserting session check mapping: %w", err)
		}
	}

	if updateMax {
		if err := indexUpdateMaxTxn(tx, idx, "sessions"); err != nil {
			return fmt.Errorf("failed updating sessions index: %w", err)
		}
		return nil
	}
	if err := tx.Insert(tableIndex, &IndexEntry{"sessions", idx}); err != nil {
		return fmt.Errorf("failed updating sessions index: %w", err)
	}
	return nil
}

// allNodeSessionsTxn gives the sessions of a node in each namespace.
func allNodeSessionsTxn(tx ReadTxn, node, partition string) (structs.Sessions, error) {
	entMeta := acl.NewEnterpriseMetaWithPartition(partition, acl.WildcardName)
	return nodeSessionsTxn(tx, nil, node, &entMeta)
}

// nodeSessionsTxn gives the sessions of a node in the namespace of entMeta.
// The node index has no namespace, so a filter removes the sessions of the
// other namespaces.
func nodeSessionsTxn(tx ReadTxn, ws memdb.WatchSet, node string, entMeta *acl.EnterpriseMeta) (structs.Sessions, error) {
	iter, err := tx.Get(tableSessions, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(entMeta.PartitionOrDefault()),
	})
	if err != nil {
		return nil, fmt.Errorf("failed session lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	sessions := inTenancy(iter, entMeta.PartitionOrDefault(), entMeta.NamespaceOrDefault())

	var result structs.Sessions
	for raw := sessions.Next(); raw != nil; raw = sessions.Next() {
		result = append(result, asType[*structs.Session](raw))
	}
	return result, nil
}

// sessionMaxIndex gives the index of the sessions table.
func sessionMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, "sessions")
}

// validateSessionChecksTxn checks that each check of the session exists and
// is not critical.
func validateSessionChecksTxn(tx ReadTxn, session *structs.Session) error {
	for _, checkID := range session.NamespacedCheckIDs() {
		check, err := tx.First(tableChecks, indexID, NodeCheckQuery{
			Node:           session.Node,
			CheckID:        string(checkID.ID),
			EnterpriseMeta: checkID.EnterpriseMeta,
		})
		if err != nil {
			return fmt.Errorf("failed check lookup: %w", err)
		}
		if check == nil {
			return fmt.Errorf("missing check '%s' registration", checkID.ID)
		}

		status := asType[*structs.HealthCheck](check).Status
		if status == api.HealthCritical {
			return fmt.Errorf("check '%s' is in %s state", checkID.ID, status)
		}
	}
	return nil
}

// SessionList gives all the active sessions.
func (s *Store) SessionList(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, structs.Sessions, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := sessionMaxIndex(tx, entMeta)

	var result structs.Sessions
	iter, err := tx.Get(tableSessions, indexID+"_prefix", Query{})
	if err != nil {
		return 0, nil, fmt.Errorf("failed session lookup: %w", err)
	}
	ws.Add(iter.WatchCh())
	sessions := inTenancy(iter, entMeta.PartitionOrDefault(), entMeta.NamespaceOrDefault())
	for raw := sessions.Next(); raw != nil; raw = sessions.Next() {
		result = append(result, asType[*structs.Session](raw))
	}

	return idx, result, nil
}

// maxIndexTxnSessions gives the index of the sessions table.
func maxIndexTxnSessions(tx *memdb.Txn, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableSessions)
}

// SessionListAll gives the active sessions of each namespace.
func (s *Store) SessionListAll(ws memdb.WatchSet) (uint64, structs.Sessions, error) {
	return s.SessionList(ws, acl.WildcardEnterpriseMeta())
}
