// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
)

// Query is a query for an index with one value, with the enterprise data.
type Query struct {
	Value    string
	PeerName string
	acl.EnterpriseMeta
}

// PeerOrEmpty gives the peer name, or "" for the local cluster.
func (q Query) PeerOrEmpty() string {
	return q.PeerName
}

// IDValue gives the value of the query.
func (q Query) IDValue() string {
	return q.Value
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q Query) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q Query) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// MultiQuery is a query with more than one value.
type MultiQuery struct {
	Value []string
	acl.EnterpriseMeta
}

// IDValue gives the values of the query.
func (q MultiQuery) IDValue() []string {
	return q.Value
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q MultiQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q MultiQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// indexFromQuery gives an index key from the lowercase form of Query.Value.
func indexFromQuery(q Query) ([]byte, error) {
	var b indexBuilder
	b.String(strings.ToLower(q.Value))
	return b.Bytes(), nil
}

// uuidStringToBytes gives the bytes of a UUID with 36 characters.
func uuidStringToBytes(uuid string) ([]byte, error) {
	if l := len(uuid); l != 36 {
		return nil, fmt.Errorf("UUID must be 36 characters")
	}
	return parseUUIDString(uuid)
}

// variableLengthUUIDStringToBytes gives the bytes of a UUID prefix with 36
// characters or fewer.
func variableLengthUUIDStringToBytes(uuid string) ([]byte, error) {
	if l := len(uuid); l > 36 {
		return nil, fmt.Errorf("invalid UUID length: a UUID has 36 characters; got %d", l)
	}
	return parseUUIDString(uuid)
}

// parseUUIDString is a changed copy of memdb.UUIDFieldIndex.parseString.
// The caller checks the length.
func parseUUIDString(uuid string) ([]byte, error) {
	hyphens := strings.Count(uuid, "-")
	if hyphens > 4 {
		return nil, fmt.Errorf(`a UUID has a maximum of 4 "-"; got %d`, hyphens)
	}

	// The hex digits are the UUID without the "-" characters.
	sanitized := strings.ReplaceAll(uuid, "-", "")
	sanitizedLength := len(sanitized)
	if sanitizedLength%2 != 0 {
		return nil, fmt.Errorf("UUID (without hyphens) must be even length")
	}

	dec, err := hex.DecodeString(sanitized)
	if err != nil {
		return nil, fmt.Errorf("invalid UUID: %w", err)
	}
	return dec, nil
}

// BoolQuery is a query for a bool value, with the enterprise data.
type BoolQuery struct {
	Value bool
	acl.EnterpriseMeta
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q BoolQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q BoolQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// KeyValueQuery is a query for a key and a value, with the enterprise data.
type KeyValueQuery struct {
	Key      string
	Value    string
	PeerName string
	acl.EnterpriseMeta
}

// PeerOrEmpty gives the peer name, or "" for the local cluster.
func (q KeyValueQuery) PeerOrEmpty() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.PeerName
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q KeyValueQuery) NamespaceOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q KeyValueQuery) PartitionOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.PartitionOrDefault()
}

// indexFromKeyValueQuery gives an index key from the key and the value. The
// key is case-sensitive.
func indexFromKeyValueQuery(q KeyValueQuery) ([]byte, error) { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	var b indexBuilder
	b.String(q.Key)
	b.String(q.Value)
	return b.Bytes(), nil
}

// AuthMethodQuery is a query for the tokens or the rules of an auth method.
type AuthMethodQuery struct {
	Value             string
	AuthMethodEntMeta acl.EnterpriseMeta
	acl.EnterpriseMeta
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q AuthMethodQuery) NamespaceOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q AuthMethodQuery) PartitionOrDefault() string { //nolint:gocritic // hugeParam: the memdb indexers take the query by value.
	return q.EnterpriseMeta.PartitionOrDefault()
}
