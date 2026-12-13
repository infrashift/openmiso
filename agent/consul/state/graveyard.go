// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
)

// Tombstone is the internal type used to track tombstones.
type Tombstone struct {
	Key   string
	Index uint64

	acl.EnterpriseMeta
}

// IDValue gives the key of the tombstone.
func (t Tombstone) IDValue() string {
	return t.Key
}

// Graveyard manages a set of tombstones.
type Graveyard struct {
	// gc records the time to live of each new tombstone. The leader uses
	// it to remove the old tombstones.
	gc *TombstoneGC
}

// NewGraveyard returns a new graveyard.
func NewGraveyard(gc *TombstoneGC) *Graveyard {
	return &Graveyard{gc: gc}
}

// InsertTxn adds a new tombstone.
func (g *Graveyard) InsertTxn(tx WriteTxn, key string, idx uint64, entMeta *acl.EnterpriseMeta) error {
	stone := &Tombstone{
		Key:   key,
		Index: idx,
	}
	if entMeta != nil {
		stone.EnterpriseMeta = *entMeta
	}

	// Insert the tombstone.
	if err := g.insertTombstoneWithTxn(tx, "tombstones", stone, false); err != nil {
		return fmt.Errorf("failed inserting tombstone: %w", err)
	}

	// When the graveyard has a GC, tell it that this index needs a reap.
	if g.gc != nil {
		tx.Defer(func() { g.gc.Hint(idx) })
	}
	return nil
}

// DumpTxn returns all the tombstones.
func (g *Graveyard) DumpTxn(tx ReadTxn) (memdb.ResultIterator, error) {
	return tx.Get(tableTombstones, indexID)
}

// RestoreTxn adds a tombstone from a snapshot. For other inserts, use
// InsertTxn.
func (g *Graveyard) RestoreTxn(tx WriteTxn, stone *Tombstone) error {
	if err := g.insertTombstoneWithTxn(tx, "tombstones", stone, true); err != nil {
		return fmt.Errorf("failed inserting tombstone: %w", err)
	}

	return nil
}

// ReapTxn deletes each tombstone with an index that is less than or equal to
// idx. So the number of tombstones does not grow without a limit.
func (g *Graveyard) ReapTxn(tx WriteTxn, idx uint64) error {
	// memdb has no index on a number, so this scans the full table. The table
	// is in memory and the reap is not frequent.
	stones, err := tx.Get(tableTombstones, indexID)
	if err != nil {
		return fmt.Errorf("failed querying tombstones: %w", err)
	}

	// Find the tombstones to delete.
	var objs []interface{}
	for stone := stones.Next(); stone != nil; stone = stones.Next() {
		if asType[*Tombstone](stone).Index <= idx {
			objs = append(objs, stone)
		}
	}

	// Delete the tombstones in a second loop. A delete in the first loop
	// changes the iterator.
	for _, obj := range objs {
		if err := tx.Delete("tombstones", obj); err != nil {
			return fmt.Errorf("failed deleting tombstone: %w", err)
		}
	}
	return nil
}
