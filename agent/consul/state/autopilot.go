// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

// autopilotConfigTableSchema gives the table schema of the autopilot
// configuration.
func autopilotConfigTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: "autopilot-config",
		Indexes: map[string]*memdb.IndexSchema{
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

// Autopilot gives the autopilot configuration of the snapshot.
func (s *Snapshot) Autopilot() (*structs.AutopilotConfig, error) {
	c, err := s.tx.First("autopilot-config", "id")
	if err != nil {
		return nil, err
	}

	config, ok := c.(*structs.AutopilotConfig)
	if !ok {
		return nil, nil
	}

	return config, nil
}

// Autopilot adds the autopilot configuration of a snapshot.
func (s *Restore) Autopilot(config *structs.AutopilotConfig) error {
	if err := s.tx.Insert("autopilot-config", config); err != nil {
		return fmt.Errorf("failed restoring autopilot config: %w", err)
	}

	return nil
}

// AutopilotConfig gives the autopilot configuration.
func (s *Store) AutopilotConfig() (uint64, *structs.AutopilotConfig, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	c, err := tx.First("autopilot-config", "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed autopilot config lookup: %w", err)
	}

	config, ok := c.(*structs.AutopilotConfig)
	if !ok {
		return 0, nil, nil
	}

	return config.ModifyIndex, config, nil
}

// AutopilotSetConfig sets the autopilot configuration.
func (s *Store) AutopilotSetConfig(idx uint64, config *structs.AutopilotConfig) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := autopilotSetConfigTxn(tx, idx, config); err != nil {
		return err
	}

	return tx.Commit()
}

// AutopilotCASConfig sets the autopilot configuration only when cidx is the
// ModifyIndex of the current configuration. Else it does nothing and gives
// false.
func (s *Store) AutopilotCASConfig(idx, cidx uint64, config *structs.AutopilotConfig) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	current, err := tx.First("autopilot-config", "id")
	if err != nil {
		return false, fmt.Errorf("failed autopilot config lookup: %w", err)
	}

	// A different index means a different configuration. Do not change it.
	e, ok := current.(*structs.AutopilotConfig)
	if !ok || e.ModifyIndex != cidx {
		return false, nil
	}

	if setErr := autopilotSetConfigTxn(tx, idx, config); setErr != nil {
		return false, setErr
	}

	err = tx.Commit()
	return err == nil, err
}

// autopilotSetConfigTxn writes the autopilot configuration and sets its
// indexes.
func autopilotSetConfigTxn(tx WriteTxn, idx uint64, config *structs.AutopilotConfig) error {
	current, err := tx.First("autopilot-config", "id")
	if err != nil {
		return fmt.Errorf("failed autopilot config lookup: %w", err)
	}

	if current != nil {
		config.CreateIndex = asType[*structs.AutopilotConfig](current).CreateIndex
	} else {
		config.CreateIndex = idx
	}
	config.ModifyIndex = idx

	if err := tx.Insert("autopilot-config", config); err != nil {
		return fmt.Errorf("failed updating autopilot config: %w", err)
	}
	return nil
}
