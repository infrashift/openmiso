// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const tableFederationStates = "federation-states"

// federationStateTableSchema gives the table schema of the federation
// states.
func federationStateTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableFederationStates,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field:     "Datacenter",
					Lowercase: true,
				},
			},
		},
	}
}

// FederationStates gives the federation states of the snapshot.
func (s *Snapshot) FederationStates() ([]*structs.FederationState, error) {
	configs, err := s.tx.Get(tableFederationStates, "id")
	if err != nil {
		return nil, err
	}

	var ret []*structs.FederationState
	for wrapped := configs.Next(); wrapped != nil; wrapped = configs.Next() {
		ret = append(ret, asType[*structs.FederationState](wrapped))
	}

	return ret, nil
}

// FederationState adds a federation state from a snapshot.
func (s *Restore) FederationState(g *structs.FederationState) error {
	if err := s.tx.Insert(tableFederationStates, g); err != nil {
		return fmt.Errorf("failed restoring federation state object: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, g.ModifyIndex, tableFederationStates); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// FederationStateBatchSet adds or replaces a batch of federation states in
// one transaction.
func (s *Store) FederationStateBatchSet(idx uint64, configs structs.FederationStates) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, config := range configs {
		if err := federationStateSetTxn(tx, idx, config); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// FederationStateSet adds or replaces a federation state.
func (s *Store) FederationStateSet(idx uint64, config *structs.FederationState) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := federationStateSetTxn(tx, idx, config); err != nil {
		return err
	}

	return tx.Commit()
}

// federationStateSetTxn adds or replaces a federation state in the
// transaction tx. The state must have a datacenter.
func federationStateSetTxn(tx WriteTxn, idx uint64, config *structs.FederationState) error {
	if config.Datacenter == "" {
		return fmt.Errorf("missing datacenter on federation state")
	}

	currentRaw, err := tx.First(tableFederationStates, "id", config.Datacenter)
	if err != nil {
		return fmt.Errorf("failed federation state lookup: %w", err)
	}

	config.CreateIndex = idx
	if currentRaw != nil {
		config.CreateIndex = asType[*structs.FederationState](currentRaw).CreateIndex
	}
	config.ModifyIndex = idx

	// Replication sets PrimaryModifyIndex. A zero value means a write to the
	// federation state of the primary datacenter, so use the new index.
	if config.PrimaryModifyIndex == 0 {
		config.PrimaryModifyIndex = idx
	}

	if err := tx.Insert(tableFederationStates, config); err != nil {
		return fmt.Errorf("failed inserting federation state: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableFederationStates, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// FederationStateGet gives the federation state of a datacenter.
func (s *Store) FederationStateGet(ws memdb.WatchSet, datacenter string) (uint64, *structs.FederationState, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return federationStateGetTxn(tx, ws, datacenter)
}

// federationStateGetTxn gives the federation state of a datacenter in the
// transaction tx.
func federationStateGetTxn(tx ReadTxn, ws memdb.WatchSet, datacenter string) (uint64, *structs.FederationState, error) {
	idx := maxIndexTxn(tx, tableFederationStates)

	watchCh, current, err := tx.FirstWatch(tableFederationStates, "id", datacenter)
	if err != nil {
		return 0, nil, fmt.Errorf("failed federation state lookup: %w", err)
	}
	ws.Add(watchCh)

	if current == nil {
		return idx, nil, nil
	}

	config, ok := current.(*structs.FederationState)
	if !ok {
		return 0, nil, fmt.Errorf("federation state %q is an invalid type: %T", datacenter, current)
	}

	return idx, config, nil
}

// FederationStateList gives all the federation states.
func (s *Store) FederationStateList(ws memdb.WatchSet) (uint64, []*structs.FederationState, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return federationStateListTxn(tx, ws)
}

// federationStateListTxn gives all the federation states in the
// transaction tx.
func federationStateListTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, []*structs.FederationState, error) {
	idx := maxIndexTxn(tx, tableFederationStates)

	iter, err := tx.Get(tableFederationStates, "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed federation state lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var results []*structs.FederationState
	for v := iter.Next(); v != nil; v = iter.Next() {
		results = append(results, asType[*structs.FederationState](v))
	}
	return idx, results, nil
}

// FederationStateDelete deletes the federation state of a datacenter.
func (s *Store) FederationStateDelete(idx uint64, datacenter string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := federationStateDeleteTxn(tx, idx, datacenter); err != nil {
		return err
	}

	return tx.Commit()
}

// FederationStateBatchDelete deletes the federation states of the
// datacenters in one transaction.
func (s *Store) FederationStateBatchDelete(idx uint64, datacenters []string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, datacenter := range datacenters {
		if err := federationStateDeleteTxn(tx, idx, datacenter); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// federationStateDeleteTxn deletes the federation state of a datacenter in
// the transaction tx. When the state does not exist, it does nothing.
func federationStateDeleteTxn(tx WriteTxn, idx uint64, datacenter string) error {
	current, err := tx.First(tableFederationStates, "id", datacenter)
	if err != nil {
		return fmt.Errorf("failed federation state lookup: %w", err)
	}
	if current == nil {
		return nil
	}

	if err := tx.Delete(tableFederationStates, current); err != nil {
		return fmt.Errorf("failed removing federation state: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableFederationStates, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}
