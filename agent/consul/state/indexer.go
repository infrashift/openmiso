// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/lib/assert"
)

// indexerSingle implements memdb.Indexer and memdb.SingleIndexer. A
// memdb.IndexSchema uses it to get the index values of memdb.Txn operations
// from functions.
//
// R is the type of the read argument. W is the type of the written object.
type indexerSingle[R, W any] struct {
	// readIndex gives the key for Txn.Get, Txn.First and the other reads.
	readIndex[R]
	// writeIndex gives the key for Txn.Insert, Txn.Delete and the other
	// writes.
	writeIndex[W]
}

// indexerMulti implements memdb.Indexer and memdb.MultiIndexer. A
// memdb.IndexSchema uses it to get the index values of memdb.Txn operations
// from functions.
//
// R is the type of the read argument. W is the type of the written object.
type indexerMulti[R, W any] struct {
	// readIndex gives the key for Txn.Get, Txn.First and the other reads.
	readIndex[R]
	// writeIndexMulti gives the keys for Txn.Insert, Txn.Delete and the
	// other writes.
	writeIndexMulti[W]
}

// indexerSingleWithPrefix is an indexerSingle that also gives prefix keys.
//
// R is the type of the read argument. W is the type of the written object.
// P is the type of the prefix argument.
type indexerSingleWithPrefix[R, W, P any] struct {
	readIndex[R]
	writeIndex[W]
	prefixIndex[P]
}

// readIndex implements memdb.Indexer with a function.
//
// A readIndex function has one argument, not a list as memdb.Indexer has.
// For an index of more than one value, use a struct with more than one field.
//
// semscope: allow(NASA-P10-09) each index schema gives a named function, so a reader and a tool can follow it.
type readIndex[R any] func(arg R) ([]byte, error)

// FromArgs gives the read key of one argument.
func (f readIndex[R]) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("index supports only a single arg")
	}
	arg, ok := args[0].(R)
	if !ok {
		var typ R
		return nil, fmt.Errorf("unexpected type %T, does not implement %T", args[0], typ)
	}
	return f(arg)
}

// errMissingValueForIndex tells that an object has no value for an index.
//
// semscope: allow(NASA-P10-06) a sentinel error.
var errMissingValueForIndex = fmt.Errorf("object is missing a value for this index")

// writeIndex implements memdb.SingleIndexer with a function.
//
// The function gives errMissingValueForIndex when the object has no value
// for the index. FromObject then gives false, as memdb.SingleIndexer needs.
//
// semscope: allow(NASA-P10-09) each index schema gives a named function, so a reader and a tool can follow it.
type writeIndex[W any] func(raw W) ([]byte, error)

// FromObject gives the write key of an object. The first result is false
// when the object has no value for the index.
func (f writeIndex[W]) FromObject(raw interface{}) (ok bool, key []byte, err error) {
	obj, ok := raw.(W)
	if !ok {
		var typ W
		return false, nil, fmt.Errorf("unexpected type %T, does not implement %T", raw, typ)
	}
	v, err := f(obj)
	if errors.Is(err, errMissingValueForIndex) {
		return false, nil, nil
	}
	return err == nil, v, err
}

// writeIndexMulti implements memdb.MultiIndexer with a function.
//
// The function gives errMissingValueForIndex when the object has no value
// for the index. FromObject then gives false, as memdb.MultiIndexer needs.
//
// semscope: allow(NASA-P10-09) each index schema gives a named function, so a reader and a tool can follow it.
type writeIndexMulti[W any] func(raw W) ([][]byte, error)

// FromObject gives the write keys of an object. The first result is false
// when the object has no value for the index.
func (f writeIndexMulti[W]) FromObject(raw interface{}) (ok bool, keys [][]byte, err error) {
	obj, ok := raw.(W)
	if !ok {
		var typ W
		return false, nil, fmt.Errorf("unexpected type %T, does not implement %T", raw, typ)
	}
	v, err := f(obj)
	if errors.Is(err, errMissingValueForIndex) {
		return false, nil, nil
	}
	return err == nil, v, err
}

// prefixIndex implements memdb.PrefixIndexer with a function.
//
// semscope: allow(NASA-P10-09) each index schema gives a named function, so a reader and a tool can follow it.
type prefixIndex[P any] func(args P) ([]byte, error)

// PrefixFromArgs gives the prefix key of one argument.
func (f prefixIndex[P]) PrefixFromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("index supports only a single arg")
	}
	arg, ok := args[0].(P)
	if !ok {
		var typ P
		return nil, fmt.Errorf("unexpected type %T, does not implement %T", args[0], typ)
	}
	return f(arg)
}

const null = "\x00"

// indexBuilder is a buffer that makes memdb index values.
type indexBuilder bytes.Buffer

// newIndexBuilder gives an indexBuilder with the capacity size.
func newIndexBuilder(size int) *indexBuilder {
	buff := make([]byte, 0, size)
	b := bytes.NewBuffer(buff)
	return (*indexBuilder)(b)
}

// String adds the string and a null terminator to the buffer.
func (b *indexBuilder) String(v string) {
	buf := (*bytes.Buffer)(b)
	_, errV := buf.WriteString(v)
	_, errNull := buf.WriteString(null)
	assert.That(errV == nil && errNull == nil, "a bytes.Buffer write gives a nil error")
}

// Int64 adds the varint form of v to the buffer.
func (b *indexBuilder) Int64(v int64) {
	buf := make([]byte, binary.MaxVarintLen64)
	binary.PutVarint(buf, v)
	b.Raw(buf)
}

// Raw adds the bytes to the buffer without a null terminator. Use it only
// for a value with a fixed length, or for the last part of a prefix key.
func (b *indexBuilder) Raw(v []byte) {
	_, err := (*bytes.Buffer)(b).Write(v)
	assert.That(err == nil, "a bytes.Buffer write gives a nil error")
}

// Bytes gives the contents of the buffer.
func (b *indexBuilder) Bytes() []byte {
	return (*bytes.Buffer)(b).Bytes()
}

// singleValueID is the interface of a type with one ID and the enterprise
// data of the ID.
type singleValueID interface {
	IDValue() string
	PartitionOrDefault() string
	NamespaceOrDefault() string
}

// multiValueID is the interface of a type with an ID of more than one part
// and the enterprise data of the ID.
type multiValueID interface {
	IDValue() []string
	PartitionOrDefault() string
	NamespaceOrDefault() string
}

// indexFromIDValueLowerCase gives an index key from the lowercase ID of a
// singleValueID.
func indexFromIDValueLowerCase(e singleValueID) ([]byte, error) {
	v := strings.ToLower(e.IDValue())
	if v == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(v)
	return b.Bytes(), nil
}

// indexFromMultiValueID gives an index key from the lowercase parts of the ID
// of a multiValueID. Each part must have a value.
func indexFromMultiValueID(e multiValueID) ([]byte, error) {
	var b indexBuilder
	for _, v := range e.IDValue() {
		if v == "" {
			return nil, errMissingValueForIndex
		}
		b.String(strings.ToLower(v))
	}
	return b.Bytes(), nil
}

// Bool adds one byte for v to the buffer.
func (b *indexBuilder) Bool(v bool) {
	b.Raw([]byte{intFromBool(v)})
}

// TimeQuery is a query for a time, with the enterprise data.
type TimeQuery struct {
	Value time.Time
	acl.EnterpriseMeta
}

// NamespaceOrDefault gives the namespace. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q TimeQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition. acl.EnterpriseMeta has a pointer
// receiver for this method, so the value type needs its own method.
func (q TimeQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// Time adds the Unix seconds of t to the buffer, as a big-endian uint64. A
// time before 1970 gives 0, so it sorts before each later time.
func (b *indexBuilder) Time(t time.Time) {
	var secs uint64
	if val := t.Unix(); val > 0 {
		secs = uint64(val)
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, secs)
	b.Raw(buf)
}
