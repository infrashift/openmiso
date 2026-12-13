// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

// txnKVS runs one KV operation of a transaction.
func (s *Store) txnKVS(tx WriteTxn, idx uint64, op *structs.TxnKVOp) (structs.TxnResults, error) {
	var entry *structs.DirEntry
	var err error
	switch op.Verb {
	case api.KVGetTree:
		return s.txnKVSGetTree(tx, op)
	case api.KVGet, api.KVGetOrEmpty, api.KVCheckSession, api.KVCheckIndex, api.KVCheckNotExists:
		entry, err = txnKVSRead(tx, op)
	default:
		entry, err = s.txnKVSWrite(tx, idx, op)
	}
	if err != nil {
		return nil, err
	}
	return kvsTxnResults(op.Verb, entry), nil
}

// txnKVSWrite runs one KV write of a transaction. It gives the entry to put
// in the result, or nil.
func (s *Store) txnKVSWrite(tx WriteTxn, idx uint64, op *structs.TxnKVOp) (*structs.DirEntry, error) {
	key := op.DirEnt.Key
	switch op.Verb {
	case api.KVSet:
		return &op.DirEnt, kvsSetTxn(tx, idx, &op.DirEnt, false)
	case api.KVDelete:
		return nil, s.kvsDeleteTxn(tx, idx, key, &op.DirEnt.EnterpriseMeta)
	case api.KVDeleteCAS:
		ok, err := s.kvsDeleteCASTxn(tx, idx, op.DirEnt.ModifyIndex, key, &op.DirEnt.EnterpriseMeta)
		return nil, casError(ok, err, fmt.Sprintf("failed to delete key %q, index is stale", key))
	case api.KVDeleteTree:
		return nil, s.kvsDeleteTreeTxn(tx, idx, key, &op.DirEnt.EnterpriseMeta)
	case api.KVCAS:
		ok, err := kvsSetCASTxn(tx, idx, &op.DirEnt)
		return &op.DirEnt, casError(ok, err, fmt.Sprintf("failed to set key %q, index is stale", key))
	case api.KVLock:
		ok, err := kvsLockTxn(tx, idx, &op.DirEnt)
		return &op.DirEnt, casError(ok, err, fmt.Sprintf("failed to lock key %q, lock is already held", key))
	case api.KVUnlock:
		ok, err := kvsUnlockTxn(tx, idx, &op.DirEnt)
		return &op.DirEnt, casError(ok, err,
			fmt.Sprintf("failed to unlock key %q, lock isn't held, or is held by another session", key))
	default:
		return nil, fmt.Errorf("unknown KV verb %q", op.Verb)
	}
}

// txnKVSRead runs one KV read or check of a transaction.
func txnKVSRead(tx WriteTxn, op *structs.TxnKVOp) (*structs.DirEntry, error) {
	key := op.DirEnt.Key
	switch op.Verb {
	case api.KVGet:
		_, entry, err := kvsGetTxn(tx, nil, key, op.DirEnt.EnterpriseMeta)
		if entry == nil && err == nil {
			err = fmt.Errorf("key %q doesn't exist", key)
		}
		return entry, err
	case api.KVGetOrEmpty:
		_, entry, err := kvsGetTxn(tx, nil, key, op.DirEnt.EnterpriseMeta)
		if entry == nil && err == nil {
			entry = &op.DirEnt
			entry.Value = nil
		}
		return entry, err
	case api.KVCheckSession:
		return kvsCheckSessionTxn(tx, key, op.DirEnt.Session, &op.DirEnt.EnterpriseMeta)
	case api.KVCheckIndex:
		return kvsCheckIndexTxn(tx, key, op.DirEnt.ModifyIndex, op.DirEnt.EnterpriseMeta)
	case api.KVCheckNotExists:
		_, entry, err := kvsGetTxn(tx, nil, key, op.DirEnt.EnterpriseMeta)
		if entry != nil && err == nil {
			err = fmt.Errorf("key %q exists", key)
		}
		return entry, err
	default:
		return nil, fmt.Errorf("unknown KV verb %q", op.Verb)
	}
}

// txnKVSGetTree gives a result for each KV entry with the prefix of the
// operation.
func (s *Store) txnKVSGetTree(tx WriteTxn, op *structs.TxnKVOp) (structs.TxnResults, error) {
	_, entries, err := s.kvsListTxn(tx, nil, op.DirEnt.Key, op.DirEnt.EnterpriseMeta)
	if err != nil {
		return nil, err
	}
	results := make(structs.TxnResults, 0, len(entries))
	for _, e := range entries {
		results = append(results, &structs.TxnResult{KV: e})
	}
	return results, nil
}

// kvsTxnResults gives the result of a KV operation. A get keeps the value.
// The other verbs give a clone without the value, so that the caller cannot
// change the entry in the store.
func kvsTxnResults(verb api.KVOp, entry *structs.DirEntry) structs.TxnResults {
	if entry == nil {
		return nil
	}
	if verb == api.KVGet || verb == api.KVGetOrEmpty {
		return structs.TxnResults{&structs.TxnResult{KV: entry}}
	}
	clone := entry.Clone()
	clone.Value = nil
	return structs.TxnResults{&structs.TxnResult{KV: clone}}
}

// casError gives err when it is not nil. Else, when the operation did not
// occur (ok is false), it gives an error with the text failure.
func casError(ok bool, err error, failure string) error {
	if err != nil {
		return err
	}
	if !ok {
		return errors.New(failure)
	}
	return nil
}

// txnSession runs one session operation of a transaction.
func txnSession(tx WriteTxn, idx uint64, op *structs.TxnSessionOp) error {
	var err error

	switch op.Verb {
	case api.SessionDelete:
		err = sessionDeleteWithSession(tx, &op.Session, idx)
	default:
		err = fmt.Errorf("unknown Session verb %q", op.Verb)
	}
	if err != nil {
		return fmt.Errorf("failed to delete session: %w", err)
	}

	return nil
}

// txnLegacyIntention runs one intention operation of a transaction.
//
// Deprecated: see TxnOp.Intention description
func txnLegacyIntention(tx WriteTxn, idx uint64, op *structs.TxnIntentionOp) error {
	// A Raft entry with a nil intention must not stop the server
	// (CVE-2026-135265).
	if op.Intention == nil {
		return fmt.Errorf("intention operation %q has no intention", op.Op)
	}
	switch op.Op {
	case structs.IntentionOpCreate, structs.IntentionOpUpdate:
		return legacyIntentionSetTxn(tx, idx, op.Intention)
	case structs.IntentionOpDelete:
		return legacyIntentionDeleteTxn(tx, idx, op.Intention.ID)
	default:
		// IntentionOpDeleteAll and IntentionOpUpsert are not available
		// through this API.
		return fmt.Errorf("unknown Intention op %q", op.Op)
	}
}

// txnNode runs one node operation of a transaction.
func (s *Store) txnNode(tx WriteTxn, idx uint64, op *structs.TxnNodeOp) (structs.TxnResults, error) {
	entry, err := s.txnNodeEntry(tx, idx, op)
	if err != nil || entry == nil {
		return nil, err
	}
	// A get keeps the entry. The other verbs give a copy, so that the caller
	// cannot change the entry in the store.
	if op.Verb == api.NodeGet {
		return structs.TxnResults{&structs.TxnResult{Node: entry}}, nil
	}
	clone := *entry
	return structs.TxnResults{&structs.TxnResult{Node: &clone}}, nil
}

// txnNodeEntry runs one node operation and gives the node to put in the
// result, or nil.
func (s *Store) txnNodeEntry(tx WriteTxn, idx uint64, op *structs.TxnNodeOp) (*structs.Node, error) {
	node := &op.Node
	switch op.Verb {
	case api.NodeGet:
		entry, err := txnGetNode(tx, node)
		if entry == nil && err == nil {
			err = fmt.Errorf("node %q doesn't exist", node.Node)
		}
		return entry, err
	case api.NodeSet:
		if err := s.ensureNodeTxn(tx, idx, false, node); err != nil {
			return nil, err
		}
		return txnGetNode(tx, node)
	case api.NodeCAS:
		ok, err := s.ensureNodeCASTxn(tx, idx, node)
		if casErr := casError(ok, err, fmt.Sprintf("failed to set node %q, index is stale", node.Node)); casErr != nil {
			return nil, casErr
		}
		return txnGetNode(tx, node)
	case api.NodeDelete:
		return nil, s.deleteNodeTxn(tx, idx, node.Node, node.GetEnterpriseMeta(), node.PeerName)
	case api.NodeDeleteCAS:
		ok, err := s.deleteNodeCASTxn(tx, idx, node.ModifyIndex, node.Node, node.GetEnterpriseMeta(), node.PeerName)
		return nil, casError(ok, err, fmt.Sprintf("failed to delete node %q, index is stale", node.Node))
	}
	return nil, fmt.Errorf("unknown Node verb %q", op.Verb)
}

// txnGetNode gives the node with the ID of node, or with its name when it
// has no ID.
func txnGetNode(tx WriteTxn, node *structs.Node) (*structs.Node, error) {
	if node.ID != "" {
		return getNodeIDTxn(tx, node.ID, node.GetEnterpriseMeta(), node.PeerName)
	}
	return getNodeTxn(tx, node.Node, node.GetEnterpriseMeta(), node.PeerName)
}

// txnService runs one service operation of a transaction.
func (s *Store) txnService(tx WriteTxn, idx uint64, op *structs.TxnServiceOp) (structs.TxnResults, error) {
	switch op.Verb {
	case api.ServiceGet:
		entry, err := getNodeServiceTxn(tx, nil, op.Node, op.Service.ID, &op.Service.EnterpriseMeta, op.Service.PeerName)
		switch {
		case err != nil:
			return nil, err
		case entry == nil:
			return nil, fmt.Errorf("service %q on node %q doesn't exist", op.Service.ID, op.Node)
		default:
			return structs.TxnResults{&structs.TxnResult{Service: entry}}, nil
		}

	case api.ServiceSet:
		if err := ensureServiceTxn(tx, idx, op.Node, false, &op.Service); err != nil {
			return nil, err
		}
		entry, err := getNodeServiceTxn(tx, nil, op.Node, op.Service.ID, &op.Service.EnterpriseMeta, op.Service.PeerName)
		return newTxnResultFromNodeServiceEntry(entry), err

	case api.ServiceCAS:
		err := ensureServiceCASTxn(tx, idx, op.Node, &op.Service)
		switch {
		case errors.Is(err, errCASCompareFailed):
			return nil, fmt.Errorf("failed to set service %q on node %q, index is stale", op.Service.ID, op.Node)
		case err != nil:
			return nil, err
		}

		entry, err := getNodeServiceTxn(tx, nil, op.Node, op.Service.ID, &op.Service.EnterpriseMeta, op.Service.PeerName)
		return newTxnResultFromNodeServiceEntry(entry), err

	case api.ServiceDelete:
		err := s.deleteServiceTxn(tx, idx, op.Node, op.Service.ID, &op.Service.EnterpriseMeta, op.Service.PeerName)
		return nil, err

	case api.ServiceDeleteCAS:
		ok, err := s.deleteServiceCASTxn(tx, idx, op.Service.ModifyIndex, op.Node, op.Service.ID, &op.Service.EnterpriseMeta, op.Service.PeerName)
		if !ok && err == nil {
			return nil, fmt.Errorf("failed to delete service %q on node %q, index is stale", op.Service.ID, op.Node)
		}
		return nil, err

	default:
		return nil, fmt.Errorf("unknown Service verb %q", op.Verb)
	}
}

// newTxnResultFromNodeServiceEntry gives a TxnResults with one result: a copy
// of entry. The copy prevents a change of the entry in the store.
func newTxnResultFromNodeServiceEntry(entry *structs.NodeService) structs.TxnResults {
	if entry == nil {
		return nil
	}
	clone := *entry
	result := structs.TxnResult{Service: &clone}
	return structs.TxnResults{&result}
}

// txnCheck runs one check operation of a transaction.
func (s *Store) txnCheck(tx WriteTxn, idx uint64, op *structs.TxnCheckOp) (structs.TxnResults, error) {
	entry, err := s.txnCheckEntry(tx, idx, op)
	if err != nil || entry == nil {
		return nil, err
	}
	// A get keeps the entry. The other verbs give a clone, so that the
	// caller cannot change the entry in the store.
	if op.Verb == api.CheckGet {
		return structs.TxnResults{&structs.TxnResult{Check: entry}}, nil
	}
	return structs.TxnResults{&structs.TxnResult{Check: entry.Clone()}}, nil
}

// txnCheckEntry runs one check operation and gives the check to put in the
// result, or nil.
func (s *Store) txnCheckEntry(tx WriteTxn, idx uint64, op *structs.TxnCheckOp) (*structs.HealthCheck, error) {
	chk := &op.Check
	switch op.Verb {
	case api.CheckGet:
		_, entry, err := getNodeCheckTxn(tx, chk.Node, chk.CheckID, &chk.EnterpriseMeta, chk.PeerName)
		if entry == nil && err == nil {
			err = fmt.Errorf("check %q on node %q doesn't exist", chk.CheckID, chk.Node)
		}
		return entry, err
	case api.CheckSet:
		if err := s.ensureCheckTxn(tx, idx, false, chk); err != nil {
			return nil, err
		}
	case api.CheckCAS:
		ok, err := s.ensureCheckCASTxn(tx, idx, chk)
		failure := fmt.Sprintf("failed to set check %q on node %q, index is stale", chk.CheckID, chk.Node)
		if casErr := casError(ok, err, failure); casErr != nil {
			return nil, casErr
		}
	case api.CheckDelete:
		return nil, s.deleteCheckTxn(tx, idx, chk.Node, chk.CheckID, &chk.EnterpriseMeta, chk.PeerName)
	case api.CheckDeleteCAS:
		ok, err := s.deleteCheckCASTxn(tx, idx, chk.ModifyIndex, chk.Node, chk.CheckID, &chk.EnterpriseMeta, chk.PeerName)
		failure := fmt.Sprintf("failed to delete check %q on node %q, index is stale", chk.CheckID, chk.Node)
		return nil, casError(ok, err, failure)
	default:
		return nil, fmt.Errorf("unknown Check verb %q", op.Verb)
	}
	// A set or a CAS gives the check as the store holds it.
	_, entry, err := getNodeCheckTxn(tx, chk.Node, chk.CheckID, &chk.EnterpriseMeta, chk.PeerName)
	return entry, err
}

// txnDispatch runs the operations in the store transaction tx.
func (s *Store) txnDispatch(tx WriteTxn, idx uint64, ops structs.TxnOps) (structs.TxnResults, structs.TxnErrors) {
	results := make(structs.TxnResults, 0, len(ops))
	errs := make(structs.TxnErrors, 0, len(ops))
	for i, op := range ops {
		var ret structs.TxnResults
		var err error

		switch {
		case op.KV != nil:
			ret, err = s.txnKVS(tx, idx, op.KV)
		case op.Node != nil:
			ret, err = s.txnNode(tx, idx, op.Node)
		case op.Service != nil:
			ret, err = s.txnService(tx, idx, op.Service)
		case op.Check != nil:
			ret, err = s.txnCheck(tx, idx, op.Check)
		case op.Session != nil:
			err = txnSession(tx, idx, op.Session)
		case op.Intention != nil:
			// TODO(ADR-0002): remove the legacy intention operation.
			err = txnLegacyIntention(tx, idx, op.Intention)
		default:
			err = fmt.Errorf("no operation specified")
		}

		results = append(results, ret...)

		// Record each error with the index of its operation.
		if err != nil {
			errs = append(errs, &structs.TxnError{
				OpIndex: i,
				What:    err.Error(),
			})
		}
	}

	if len(errs) > 0 {
		return nil, errs
	}

	return results, nil
}

// TxnRW runs the operations in one write transaction of the store. When an
// operation fails, the transaction does not commit, so the store does not
// change. The operations can read and write.
func (s *Store) TxnRW(idx uint64, ops structs.TxnOps) (structs.TxnResults, structs.TxnErrors) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	results, errs := s.txnDispatch(tx, idx, ops)
	if len(errs) > 0 {
		return nil, errs
	}

	err := tx.Commit()
	if err != nil {
		return nil, structs.TxnErrors{
			{What: err.Error(), OpIndex: 0},
		}
	}
	return results, nil
}

// TxnRO runs the operations in one read transaction of the store. The
// caller must make sure that the operations do not write. A write gives an
// error from the store.
func (s *Store) TxnRO(ops structs.TxnOps) (structs.TxnResults, structs.TxnErrors) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	results, errs := s.txnDispatch(tx, 0, ops)
	if len(errs) > 0 {
		return nil, errs
	}

	return results, nil
}
