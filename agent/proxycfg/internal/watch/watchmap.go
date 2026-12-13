// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package watch holds a map of values that each have a live watch.
package watch

import "context"

// DeepCopyable describes a type that implements the DeepCopy method. The
// method returns a safe copy: a receiver can change it, and the original
// stays the same.
type DeepCopyable[T any] interface {
	DeepCopy() T
}

// Map stores and gets values safely. It verifies that a key has a live
// watch. Call InitWatch to give a key its cancel function before a call to
// Set.
type Map[K comparable, V DeepCopyable[V]] struct {
	M map[K]watchedVal[V]
}

type watchedVal[V any] struct {
	Val *V

	// cancel is private for a good reason. A copy of Map with
	// copystructure.Copy sets cancel to nil. So the receiver of a proxy
	// config snapshot cannot call it.
	cancel context.CancelFunc
}

// NewMap returns an empty Map.
func NewMap[K comparable, V DeepCopyable[V]]() Map[K, V] {
	return Map[K, V]{M: make(map[K]watchedVal[V])}
}

// DeepCopy returns a safe copy of the Map. A receiver of the copy cannot
// change the original or cancel its watches.
func (m Map[K, V]) DeepCopy() Map[K, V] {
	dup := make(map[K]watchedVal[V], len(m.M))
	for k, v := range m.M {
		var val *V
		if v.Val != nil {
			dc := (*v.Val).DeepCopy()
			val = &dc
		}
		dup[k] = watchedVal[V]{Val: val}
	}
	return Map[K, V]{M: dup}
}

// InitWatch gives a key its cancel function. After this, Set can store a
// value for the key. The cancel function can be nil.
//
// If the key has a watch, InitWatch cancels it and replaces its data.
func (m Map[K, V]) InitWatch(key K, cancel func()) { // semscope: allow(NASA-P10-09) the caller gives the cancel function of the watch.
	if _, present := m.M[key]; present {
		m.CancelWatch(key)
	}
	m.M[key] = watchedVal[V]{
		cancel: cancel,
	}
}

// CancelWatch first calls the cancel function
// associated with the key then deletes the key
// from the map. No-op if key is not present.
func (m Map[K, V]) CancelWatch(key K) {
	if entry, ok := m.M[key]; ok {
		if entry.cancel != nil {
			entry.cancel()
		}
		delete(m.M, key)
	}
}

// IsWatched returns true after a call to InitWatch for key, until a call to
// CancelWatch for key.
func (m Map[K, V]) IsWatched(key K) bool {
	if _, present := m.M[key]; present {
		return true
	}
	return false
}

// Set stores V if K is in the map. It does nothing if InitWatch did not
// start the key, or if CancelWatch removed it.
func (m Map[K, V]) Set(key K, val V) bool {
	if entry, ok := m.M[key]; ok {
		entry.Val = &val
		m.M[key] = entry
		return true
	}
	return false
}

// Get returns the value of a key. After a call to Set, it returns (V, true).
// Else it returns the zero value (V, false).
//
// Note: after InitWatch but before Set, this function returns false.
func (m Map[K, V]) Get(key K) (V, bool) {
	if entry, ok := m.M[key]; ok {
		if entry.Val != nil {
			return *entry.Val, true
		}
	}
	var empty V
	return empty, false
}

// Len returns the number of keys that have a watch.
func (m Map[K, V]) Len() int {
	return len(m.M)
}

// ForEachKey calls f for each key of the map. The caller must get the value
// and do the nil check if necessary. The loop stops when f returns false.
// The order of the keys is random.
func (m Map[K, V]) ForEachKey(f func(K) bool) { // semscope: allow(NASA-P10-09) the caller gives the visit function.
	for k := range m.M {
		if ok := f(k); !ok {
			return
		}
	}
}

// ForEachKeyE calls f for each key of the map. The caller must get the value
// and do the nil check if necessary. When f returns an error, the loop stops
// and ForEachKeyE returns that error. The order of the keys is random.
func (m Map[K, V]) ForEachKeyE(f func(K) error) error { // semscope: allow(NASA-P10-09) the caller gives the visit function.
	for k := range m.M {
		if err := f(k); err != nil {
			return err
		}
	}
	return nil
}
