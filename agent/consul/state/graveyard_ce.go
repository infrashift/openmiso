// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func (g *Graveyard) insertTombstoneWithTxn(tx WriteTxn, _ string, stone *Tombstone, updateMax bool) error {
	if err := tx.Insert("tombstones", stone); err != nil {
		return err
	}

	if updateMax {
		if err := indexUpdateMaxTxn(tx, stone.Index, "tombstones"); err != nil {
			return fmt.Errorf("failed updating tombstone index: %w", err)
		}
	} else {
		if err := tx.Insert(tableIndex, &IndexEntry{"tombstones", stone.Index}); err != nil {
			return fmt.Errorf("failed updating tombstone index: %w", err)
		}
	}
	return nil
}

// GetMaxIndexTxn gives the highest index of the tombstones with a key that
// starts with the prefix.
func (g *Graveyard) GetMaxIndexTxn(tx ReadTxn, prefix string, entMeta *acl.EnterpriseMeta) (uint64, error) {
	var lindex uint64
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	q := Query{Value: prefix, EnterpriseMeta: *entMeta}
	stones, err := tx.Get(tableTombstones, indexID+"_prefix", q)
	if err != nil {
		return 0, fmt.Errorf("failed querying tombstones: %w", err)
	}
	for stone := stones.Next(); stone != nil; stone = stones.Next() {
		s := asType[*Tombstone](stone)
		if s.Index > lindex {
			lindex = s.Index
		}
	}
	return lindex, nil
}
