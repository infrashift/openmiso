// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
)

const tableCoordinates = "coordinates"

// indexFromCoordinate gives the index key of the node and the segment of a
// coordinate.
func indexFromCoordinate(c *structs.Coordinate) ([]byte, error) {
	if c.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	if err := addNodePartition(&b, c.PartitionOrDefault()); err != nil {
		return nil, err
	}
	b.String(strings.ToLower(c.Node))
	b.String(strings.ToLower(c.Segment))
	return b.Bytes(), nil
}

// indexNodeFromCoordinate gives the index key of the node of a coordinate.
func indexNodeFromCoordinate(c *structs.Coordinate) ([]byte, error) {
	if c.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	if err := addNodePartition(&b, c.PartitionOrDefault()); err != nil {
		return nil, err
	}
	b.String(strings.ToLower(c.Node))
	return b.Bytes(), nil
}

// indexFromCoordinateQuery gives the index key of the node and the segment
// of a query.
func indexFromCoordinateQuery(q CoordinateQuery) ([]byte, error) {
	if q.Node == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	if err := addNodePartition(&b, q.PartitionOrDefault()); err != nil {
		return nil, err
	}
	b.String(strings.ToLower(q.Node))
	b.String(strings.ToLower(q.Segment))
	return b.Bytes(), nil
}

// prefixIndexFromCoordinateQuery gives the prefix key of a query of the
// coordinates: the partition and the node name. The wildcard partition gives
// the prefix of all the keys. With the wildcard partition, a query cannot
// have a node name (ADR-0025).
func prefixIndexFromCoordinateQuery(arg any) ([]byte, error) {
	var b indexBuilder
	var partition, node string
	switch v := arg.(type) {
	case *acl.EnterpriseMeta:
		partition = v.PartitionOrDefault()
	case acl.EnterpriseMeta:
		partition = v.PartitionOrDefault()
	case Query:
		partition, node = v.PartitionOrDefault(), v.Value
	default:
		return nil, fmt.Errorf("unexpected type %T for the coordinate prefix index", arg)
	}
	if strings.EqualFold(partition, acl.WildcardPartitionName) {
		if node != "" {
			return nil, errNodeKeyWildcardPartition
		}
		return nil, nil
	}
	if err := addNodePartition(&b, partition); err != nil {
		return nil, err
	}
	if node != "" {
		b.String(strings.ToLower(node))
	}
	return b.Bytes(), nil
}

// CoordinateQuery is a query for the coordinate of a node in a segment.
type CoordinateQuery struct {
	Node      string
	Segment   string
	Partition string
}

// PartitionOrDefault gives the partition, or the default partition.
func (c CoordinateQuery) PartitionOrDefault() string {
	return acl.PartitionOrDefault(c.Partition)
}

// coordinatesTableSchema gives the table schema of the network coordinates.
func coordinatesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableCoordinates,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[CoordinateQuery, *structs.Coordinate, any]{
					readIndex:   indexFromCoordinateQuery,
					writeIndex:  indexFromCoordinate,
					prefixIndex: prefixIndexFromCoordinateQuery,
				},
			},
			indexNode: {
				Name:         indexNode,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.Coordinate]{
					readIndex:  indexWithNodePartition(indexFromQuery),
					writeIndex: indexNodeFromCoordinate,
				},
			},
		},
	}
}

// Coordinates gives all the coordinates of the snapshot.
func (s *Snapshot) Coordinates() (memdb.ResultIterator, error) {
	iter, err := s.tx.Get(tableCoordinates, indexID)
	if err != nil {
		return nil, err
	}
	return iter, nil
}

// Coordinates adds the coordinates of a snapshot. For other inserts, use
// CoordinateBatchUpdate. The batch update checked these coordinates, so this
// function does fewer checks.
func (s *Restore) Coordinates(idx uint64, updates structs.Coordinates) error {
	for _, update := range updates {
		// Ignore a coordinate that is not valid.
		if !update.Coord.IsValid() {
			continue
		}

		if err := ensureCoordinateTxn(s.tx, idx, update); err != nil {
			return fmt.Errorf("failed restoring coordinate: %w", err)
		}
	}

	return nil
}

// Coordinate gives the coordinates of a node, with the network segment as
// the key.
func (s *Store) Coordinate(ws memdb.WatchSet, node string, entMeta *acl.EnterpriseMeta) (uint64, lib.CoordinateSet, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	tableIdx := coordinatesMaxIndex(tx, entMeta)

	iter, err := tx.Get(tableCoordinates, indexNode, Query{
		Value:          node,
		EnterpriseMeta: *entMeta,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("failed coordinate lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	results := make(lib.CoordinateSet)
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		coord := asType[*structs.Coordinate](raw)
		results[coord.Segment] = coord.Coord
	}
	return tableIdx, results, nil
}

// Coordinates gives the coordinates of all the nodes.
func (s *Store) Coordinates(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, structs.Coordinates, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	if entMeta == nil {
		entMeta = structs.NodeEnterpriseMetaInDefaultPartition()
	}

	idx := coordinatesMaxIndex(tx, entMeta)
	iter, err := tx.Get(tableCoordinates, indexID+"_prefix", entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed coordinate lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var results structs.Coordinates
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		results = append(results, asType[*structs.Coordinate](raw))
	}
	return idx, results, nil
}

// CoordinateBatchUpdate writes a batch of coordinates in one transaction.
func (s *Store) CoordinateBatchUpdate(idx uint64, updates structs.Coordinates) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	for _, update := range updates {
		if err := coordinateUpdateTxn(tx, idx, update); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// coordinateUpdateTxn writes one coordinate of a batch. It ignores a
// coordinate that is not valid, and a coordinate of a node that is not in the
// catalog.
func coordinateUpdateTxn(tx WriteTxn, idx uint64, update *structs.Coordinate) error {
	if !update.Coord.IsValid() {
		return nil
	}

	// When the store deletes a node, it also deletes its coordinates. A node can send a
	// coordinate before it is in the catalog. Its next coordinate then
	// gets the correct result, so ignore the coordinate and log nothing.
	entMeta := update.GetEnterpriseMeta()
	node, err := tx.First(tableNodes, indexID, Query{
		Value:          update.Node,
		EnterpriseMeta: *entMeta,
	})
	if err != nil {
		return fmt.Errorf("failed node lookup: %w", err)
	}
	if node == nil {
		return nil
	}

	if err := ensureCoordinateTxn(tx, idx, update); err != nil {
		return fmt.Errorf("failed inserting coordinate: %w", err)
	}
	return nil
}

// deleteCoordinateTxn deletes a coordinate and sets the coordinate indexes.
func deleteCoordinateTxn(tx WriteTxn, idx uint64, coord *structs.Coordinate) error {
	if err := tx.Delete(tableCoordinates, coord); err != nil {
		return fmt.Errorf("failed deleting coordinate: %w", err)
	}

	if err := updateCoordinatesIndexes(tx, idx, coord.GetEnterpriseMeta()); err != nil {
		return fmt.Errorf("failed updating coordinate index: %w", err)
	}

	return nil
}
