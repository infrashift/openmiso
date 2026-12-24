// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func prefixIndexFromQuery(arg any) ([]byte, error) {
	var b indexBuilder
	switch v := arg.(type) {
	case *acl.EnterpriseMeta:
		return nil, nil
	case acl.EnterpriseMeta:
		return nil, nil
	case Query:
		if v.Value == "" {
			return nil, nil
		}
		b.String(strings.ToLower(v.Value))
		return b.Bytes(), nil
	}

	return nil, fmt.Errorf("unexpected type %T for Query prefix index", arg)
}

// prefixIndexFromQueryWithPeer gives the prefix key of a query of a node
// table: the peer name, the partition and the node name (ADR-0025). The
// wildcard partition gives the prefix of the peer. With the wildcard
// partition, a query cannot have a node name. An EnterpriseMeta gives the
// prefix of all the keys.
func prefixIndexFromQueryWithPeer(arg any) ([]byte, error) {
	var b indexBuilder
	switch v := arg.(type) {
	case *acl.EnterpriseMeta:
		return nil, nil
	case acl.EnterpriseMeta:
		return nil, nil
	case Query:
		peer := v.PeerOrEmpty()
		if peer == "" {
			peer = structs.LocalPeerKeyword
		}
		b.String(strings.ToLower(peer))
		if strings.EqualFold(v.PartitionOrDefault(), acl.WildcardPartitionName) {
			if v.Value != "" {
				return nil, errNodeKeyWildcardPartition
			}
			return b.Bytes(), nil
		}
		if err := addNodePartition(&b, v.PartitionOrDefault()); err != nil {
			return nil, err
		}
		if v.Value == "" {
			return b.Bytes(), nil
		}
		b.String(strings.ToLower(v.Value))
		return b.Bytes(), nil
	}

	return nil, fmt.Errorf("unexpected type %T for Query prefix index", arg)
}

// prefixIndexFromQueryWithPeerWildcardable gives the index prefix for a
// query. The peer name "*" matches all the peers, but not the local peer.
// The index names each peer with the prefix "peer:".
func prefixIndexFromQueryWithPeerWildcardable(v Query) ([]byte, error) {
	var b indexBuilder

	peername := v.PeerOrEmpty()
	switch peername {
	case "":
		b.String(strings.ToLower(structs.LocalPeerKeyword))
	case "*":
		// b.Raw does not add the null terminator to the prefix.
		b.Raw([]byte("peer:"))
		return b.Bytes(), nil
	default:
		b.String(strings.ToLower("peer:" + peername))
	}

	if v.Value != "" {
		b.String(strings.ToLower(v.Value))
	}
	return b.Bytes(), nil
}

// indexFromAuthMethodQuery gives the key of an auth method: the name in
// lowercase and the namespace of the auth method (ADR-0024).
func indexFromAuthMethodQuery(q AuthMethodQuery) ([]byte, error) { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	var b indexBuilder
	b.String(strings.ToLower(q.Value))
	addTenancy(&b, q.AuthMethodEntMeta.PartitionOrDefault(), q.AuthMethodEntMeta.NamespaceOrDefault())
	return b.Bytes(), nil
}

// prefixIndexFromAuthMethodQuery gives the prefix key of an auth method. A
// wildcard namespace gives a key for the auth methods with the name in each
// namespace of the partition.
func prefixIndexFromAuthMethodQuery(arg any) ([]byte, error) {
	q, ok := arg.(AuthMethodQuery)
	if !ok {
		return nil, fmt.Errorf("unexpected type %T for AuthMethodQuery prefix index", arg)
	}
	return indexFromAuthMethodQuery(q)
}

// indexFromNamespacedQuery gives the key of a query in a table in a
// namespace: the value in lowercase and the namespace (ADR-0024).
func indexFromNamespacedQuery(q Query) ([]byte, error) {
	var b indexBuilder
	b.String(strings.ToLower(q.Value))
	addTenancy(&b, q.EnterpriseMeta.PartitionOrDefault(), q.EnterpriseMeta.NamespaceOrDefault())
	return b.Bytes(), nil
}
