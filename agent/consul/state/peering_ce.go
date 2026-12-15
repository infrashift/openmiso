// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// peeringNameKey gives the key of a peer name in a partition. The partition
// is in front of the name, so that the partition is a prefix of the keys of
// its peers (ADR-0025).
func peeringNameKey(partition, name string) []byte {
	partition = strings.ToLower(acl.PartitionOrDefault(partition))
	name = strings.ToLower(name)
	b := newIndexBuilder(len(partition) + len(name) + 2)
	b.String(partition)
	b.String(name)
	return b.Bytes()
}

// indexPeeringFromQuery gives the key of the peer name in the partition of
// the query. The wildcard partition is not valid, because two partitions can
// have a peer with the same name.
func indexPeeringFromQuery(q Query) ([]byte, error) {
	if q.PartitionOrDefault() == acl.WildcardPartitionName {
		return nil, errors.New("a query for one peer cannot use the wildcard partition")
	}
	return peeringNameKey(q.PartitionOrDefault(), q.Value), nil
}

// prefixIndexPeering gives the prefix of the peers in a partition. The
// wildcard partition gives the prefix of all the peers.
func prefixIndexPeering(entMeta acl.EnterpriseMeta) ([]byte, error) {
	partition := strings.ToLower(entMeta.PartitionOrDefault())
	if partition == acl.WildcardPartitionName {
		return nil, nil
	}
	b := newIndexBuilder(len(partition) + 1)
	b.String(partition)
	return b.Bytes(), nil
}

// indexFromPeering gives the key of the name of a peering.
func indexFromPeering(p *pbpeering.Peering) ([]byte, error) {
	if p.Name == "" {
		return nil, errMissingValueForIndex
	}
	return peeringNameKey(p.Partition, p.Name), nil
}

// indexFromPeeringTrustBundle gives the key of the peer name of a trust
// bundle.
func indexFromPeeringTrustBundle(ptb *pbpeering.PeeringTrustBundle) ([]byte, error) {
	if ptb.PeerName == "" {
		return nil, errMissingValueForIndex
	}
	return peeringNameKey(ptb.Partition, ptb.PeerName), nil
}

func updatePeeringTableIndexes(tx WriteTxn, idx uint64, _ string) error {
	if err := tx.Insert(tableIndex, &IndexEntry{Key: tablePeering, Value: idx}); err != nil {
		return fmt.Errorf("failed updating table index: %w", err)
	}
	return nil
}

func updatePeeringTrustBundlesTableIndexes(tx WriteTxn, idx uint64, _ string) error {
	if err := tx.Insert(tableIndex, &IndexEntry{Key: tablePeeringTrustBundles, Value: idx}); err != nil {
		return fmt.Errorf("failed updating table index: %w", err)
	}
	return nil
}
