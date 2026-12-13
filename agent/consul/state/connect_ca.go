// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableConnectCABuiltin       = "connect-ca-builtin"
	tableConnectCABuiltinSerial = "connect-ca-builtin-serial"
	tableConnectCAConfig        = "connect-ca-config"
	tableConnectCARoots         = "connect-ca-roots"
	tableConnectCALeafCerts     = "connect-ca-leaf-certs"
)

// caBuiltinProviderTableSchema gives the table schema of the state of the
// built-in Connect CA provider. Only the built-in provider uses it.
func caBuiltinProviderTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableConnectCABuiltin,
		Indexes: map[string]*memdb.IndexSchema{
			"id": {
				Name:         "id",
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field: "ID",
				},
			},
		},
	}
}

// caConfigTableSchema gives the table schema of the Connect CA config.
func caConfigTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableConnectCAConfig,
		Indexes: map[string]*memdb.IndexSchema{
			// The table has one row only. The index ignores the ID field,
			// so each write replaces the same config.
			"id": {
				Name:         "id",
				AllowMissing: true,
				Unique:       true,
				Indexer: &memdb.ConditionalIndex{
					Conditional: func(_ interface{}) (bool, error) { return true, nil },
				},
			},
		},
	}
}

// caRootTableSchema gives the table schema of the Connect CA roots.
func caRootTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableConnectCARoots,
		Indexes: map[string]*memdb.IndexSchema{
			"id": {
				Name:         "id",
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field: "ID",
				},
			},
		},
	}
}

// CAConfig gives the CA config of the snapshot, or nil.
func (s *Snapshot) CAConfig() (*structs.CAConfiguration, error) {
	c, err := s.tx.First(tableConnectCAConfig, "id")
	if err != nil {
		return nil, err
	}

	config, ok := c.(*structs.CAConfiguration)
	if !ok {
		return nil, nil
	}

	return config, nil
}

// CAConfig adds the CA config from a snapshot.
func (s *Restore) CAConfig(config *structs.CAConfiguration) error {
	// Do not restore an empty CA config (upstream issue 4954).
	if config.Provider == "" {
		return nil
	}

	if err := s.tx.Insert(tableConnectCAConfig, config); err != nil {
		return fmt.Errorf("failed restoring CA config: %w", err)
	}

	return nil
}

// CAConfig gives the current CA config.
func (s *Store) CAConfig(ws memdb.WatchSet) (uint64, *structs.CAConfiguration, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return caConfigTxn(tx, ws)
}

// caConfigTxn gives the current CA config and its ModifyIndex, or nil.
func caConfigTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, *structs.CAConfiguration, error) {
	ch, c, err := tx.FirstWatch(tableConnectCAConfig, "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed CA config lookup: %w", err)
	}

	ws.Add(ch)

	config, ok := c.(*structs.CAConfiguration)
	if !ok {
		return 0, nil, nil
	}

	return config.ModifyIndex, config, nil
}

// CASetConfig sets the current CA config.
func (s *Store) CASetConfig(idx uint64, config *structs.CAConfiguration) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := s.caSetConfigTxn(idx, tx, config); err != nil {
		return err
	}

	return tx.Commit()
}

// CACheckAndSetConfig sets the CA config at the Raft index idx, if cidx is
// the ModifyIndex of the current config. If not, it gives an error and
// does not change the config.
func (s *Store) CACheckAndSetConfig(idx, cidx uint64, config *structs.CAConfiguration) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	current, err := tx.First(tableConnectCAConfig, "id")
	if err != nil {
		return false, fmt.Errorf("failed CA config lookup: %w", err)
	}

	e, ok := current.(*structs.CAConfiguration)
	if (ok && e.ModifyIndex != cidx) || (!ok && cidx != 0) {
		return false, errors.New("ModifyIndex did not match existing")
	}

	err = s.caSetConfigTxn(idx, tx, config)
	if err != nil {
		return false, err
	}

	err = tx.Commit()
	return err == nil, err
}

// caSetConfigTxn sets the CA config in the transaction tx. It keeps the
// create index and the cluster ID of the current config.
func (s *Store) caSetConfigTxn(idx uint64, tx WriteTxn, config *structs.CAConfiguration) error {
	prev, err := tx.First(tableConnectCAConfig, "id")
	if err != nil {
		return fmt.Errorf("failed CA config lookup: %w", err)
	}
	if prev != nil {
		current := asType[*structs.CAConfiguration](prev)
		config.CreateIndex = current.CreateIndex
		if config.ClusterID == "" {
			config.ClusterID = current.ClusterID
		}
	} else {
		config.CreateIndex = idx
	}
	config.ModifyIndex = idx

	if err := tx.Insert(tableConnectCAConfig, config); err != nil {
		return fmt.Errorf("failed updating CA config: %w", err)
	}
	return nil
}

// CARoots gives all the CA roots of the snapshot.
func (s *Snapshot) CARoots() (structs.CARoots, error) {
	ixns, err := s.tx.Get(tableConnectCARoots, "id")
	if err != nil {
		return nil, err
	}

	var ret structs.CARoots
	for wrapped := ixns.Next(); wrapped != nil; wrapped = ixns.Next() {
		ret = append(ret, asType[*structs.CARoot](wrapped))
	}

	return ret, nil
}

// CARoot adds a CA root from a snapshot.
func (s *Restore) CARoot(r *structs.CARoot) error {
	if err := s.tx.Insert(tableConnectCARoots, r); err != nil {
		return fmt.Errorf("failed restoring CA root: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, r.ModifyIndex, tableConnectCARoots); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// CARoots gives all the CA roots.
func (s *Store) CARoots(ws memdb.WatchSet) (uint64, structs.CARoots, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return caRootsTxn(tx, ws)
}

// caRootsTxn gives all the CA roots and the index of their table.
func caRootsTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, structs.CARoots, error) {
	idx := maxIndexTxn(tx, tableConnectCARoots)

	iter, err := tx.Get(tableConnectCARoots, "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed CA root lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var results structs.CARoots
	for v := iter.Next(); v != nil; v = iter.Next() {
		results = append(results, asType[*structs.CARoot](v))
	}
	return idx, results, nil
}

// CARootActive gives the active CA root.
func (s *Store) CARootActive(ws memdb.WatchSet) (uint64, *structs.CARoot, error) {
	// A cluster has few roots, so get all of them and find the active
	// root here.
	idx, roots, err := s.CARoots(ws)
	return idx, roots.Active(), err
}

// CARootSetCAS replaces all the CA roots with rs, if cidx is the index of
// the roots table. The boolean result tells whether the transaction
// committed.
func (s *Store) CARootSetCAS(idx, cidx uint64, rs []*structs.CARoot) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := caRootSetCASTxn(tx, idx, cidx, rs); err != nil {
		return false, err
	}

	err := tx.Commit()
	return err == nil, err
}

// caRootSetCASTxn replaces all the CA roots with rs in the transaction tx,
// if cidx is the index of the roots table. Exactly one root of rs must be
// active.
func caRootSetCASTxn(tx WriteTxn, idx, cidx uint64, rs []*structs.CARoot) error {
	activeCount := 0
	for _, r := range rs {
		if r.Active {
			activeCount++
		}
	}
	if activeCount != 1 {
		return fmt.Errorf("there must be exactly one active CA")
	}

	if midx := maxIndexTxn(tx, tableConnectCARoots); midx != cidx {
		return nil
	}

	if err := setCARootIndexesTxn(tx, idx, rs); err != nil {
		return err
	}

	_, err := tx.DeleteAll(tableConnectCARoots, "id")
	if err != nil {
		return err
	}

	for _, r := range rs {
		err = tx.Insert(tableConnectCARoots, r)
		if err != nil {
			return err
		}
	}

	if err := tx.Insert(tableIndex, &IndexEntry{tableConnectCARoots, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// setCARootIndexesTxn sets CreateIndex and ModifyIndex of each root of rs.
// A root that exists keeps its CreateIndex.
func setCARootIndexesTxn(tx WriteTxn, idx uint64, rs []*structs.CARoot) error {
	for _, r := range rs {
		if r.ID == "" {
			return ErrMissingCARootID
		}

		current, err := tx.First(tableConnectCARoots, "id", r.ID)
		if err != nil {
			return fmt.Errorf("failed CA root lookup: %w", err)
		}

		r.CreateIndex = idx
		if current != nil {
			r.CreateIndex = asType[*structs.CARoot](current).CreateIndex
		}
		r.ModifyIndex = idx
	}
	return nil
}

// CAProviderState gives all the states of the built-in provider of the
// snapshot.
func (s *Snapshot) CAProviderState() ([]*structs.CAConsulProviderState, error) {
	ixns, err := s.tx.Get(tableConnectCABuiltin, "id")
	if err != nil {
		return nil, err
	}

	var ret []*structs.CAConsulProviderState
	for wrapped := ixns.Next(); wrapped != nil; wrapped = ixns.Next() {
		ret = append(ret, asType[*structs.CAConsulProviderState](wrapped))
	}

	return ret, nil
}

// CAProviderState adds a state of the built-in provider from a snapshot.
func (s *Restore) CAProviderState(state *structs.CAConsulProviderState) error {
	if err := s.tx.Insert(tableConnectCABuiltin, state); err != nil {
		return fmt.Errorf("failed restoring built-in CA state: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, state.ModifyIndex, tableConnectCABuiltin); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// CAProviderState gives the state of the built-in CA provider with the ID,
// or nil.
func (s *Store) CAProviderState(id string) (uint64, *structs.CAConsulProviderState, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxn(tx, tableConnectCABuiltin)

	c, err := tx.First(tableConnectCABuiltin, "id", id)
	if err != nil {
		return 0, nil, fmt.Errorf("failed built-in CA state lookup: %w", err)
	}

	state, ok := c.(*structs.CAConsulProviderState)
	if !ok {
		return 0, nil, nil
	}

	return idx, state, nil
}

// CASetProviderState sets the state of the built-in CA provider.
func (s *Store) CASetProviderState(idx uint64, state *structs.CAConsulProviderState) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	current, err := tx.First(tableConnectCABuiltin, "id", state.ID)
	if err != nil {
		return false, fmt.Errorf("failed built-in CA state lookup: %w", err)
	}

	state.CreateIndex = idx
	if current != nil {
		state.CreateIndex = asType[*structs.CAConsulProviderState](current).CreateIndex
	}
	state.ModifyIndex = idx

	err = tx.Insert(tableConnectCABuiltin, state)
	if err != nil {
		return false, fmt.Errorf("failed updating built-in CA state: %w", err)
	}

	err = tx.Insert(tableIndex, &IndexEntry{tableConnectCABuiltin, idx})
	if err != nil {
		return false, fmt.Errorf("failed updating index: %w", err)
	}

	err = tx.Commit()
	return err == nil, err
}

// CADeleteProviderState deletes the state of the built-in CA provider with
// the ID.
func (s *Store) CADeleteProviderState(idx uint64, id string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	current, err := tx.First(tableConnectCABuiltin, "id", id)
	if err != nil {
		return fmt.Errorf("failed built-in CA state lookup: %w", err)
	}
	if current == nil {
		return nil
	}

	providerState := asType[*structs.CAConsulProviderState](current)

	err = tx.Delete(tableConnectCABuiltin, providerState)
	if err != nil {
		return err
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tableConnectCABuiltin, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return tx.Commit()
}

// CALeafSetIndex sets the index of the leaf certificates to index, if index
// is higher than the current index.
func (s *Store) CALeafSetIndex(idx, index uint64) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := indexUpdateMaxTxn(tx, index, tableConnectCALeafCerts); err != nil {
		return err
	}
	return tx.Commit()
}

// CARootsAndConfig gives the CA roots and the CA config, with the higher
// of their indexes.
func (s *Store) CARootsAndConfig(ws memdb.WatchSet) (uint64, structs.CARoots, *structs.CAConfiguration, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	confIdx, config, err := caConfigTxn(tx, ws)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("failed CA config lookup: %w", err)
	}

	rootsIdx, roots, err := caRootsTxn(tx, ws)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("failed CA roots lookup: %w", err)
	}

	return max(rootsIdx, confIdx), roots, config, nil
}

// CAIncrementProviderSerialNumber adds 1 to the serial number of the
// built-in CA provider and gives the new serial number.
func (s *Store) CAIncrementProviderSerialNumber(idx uint64) (uint64, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	current, err := tx.First(tableIndex, "id", tableConnectCABuiltinSerial)
	if err != nil {
		return 0, fmt.Errorf("failed built-in CA serial number lookup: %w", err)
	}

	var last uint64
	if current != nil {
		last = asType[*IndexEntry](current).Value
	} else {
		// The first serial number comes from the highest Raft index of
		// the provider table.
		last = maxIndexTxn(tx, tableConnectCABuiltin)
	}
	next := last + 1

	err = tx.Insert(tableIndex, &IndexEntry{tableConnectCABuiltinSerial, next})
	if err != nil {
		return 0, fmt.Errorf("failed updating index: %w", err)
	}

	err = tx.Commit()
	return next, err
}
