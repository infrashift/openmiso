// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func coordinatesMaxIndex(tx ReadTxn, _ *acl.EnterpriseMeta) uint64 {
	return maxIndexTxn(tx, tableCoordinates)
}

func updateCoordinatesIndexes(tx WriteTxn, idx uint64, _ *acl.EnterpriseMeta) error {
	// Update the index.
	if err := indexUpdateMaxTxn(tx, idx, tableCoordinates); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

func ensureCoordinateTxn(tx WriteTxn, idx uint64, coord *structs.Coordinate) error {
	// The state store keeps the partition empty.
	coord.Partition = ""

	if err := tx.Insert(tableCoordinates, coord); err != nil {
		return fmt.Errorf("failed inserting coordinate: %w", err)
	}

	if err := updateCoordinatesIndexes(tx, idx, coord.GetEnterpriseMeta()); err != nil {
		return fmt.Errorf("failed updating coordinate index: %w", err)
	}

	return nil
}
