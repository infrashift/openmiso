// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"strings"
	"sync"
	"time"

	"github.com/infrashift/openmiso/acl"
)

// Delay holds the locks that a session cannot get for a time. The store
// can release a lock by force, for example after a failed health check. Then
// the lock gets the LockDelay of the session, and no other session can get
// the lock during that time. This prevents a split brain, as the lock delay
// of Chubby does.
//
// The delay uses the clock of each server, and the clocks do not agree. So
// KVSLock ignores the delay: a follower that rejects a lock that the leader
// accepts gives a different FSM. Only the leader checks the delay, and the
// followers apply the Raft log as it is.
type Delay struct {
	// delay maps each namespace and key to the end time of its delay. See
	// delayKey.
	delay map[string]time.Time

	// lock protects the delay map.
	lock sync.RWMutex
}

// NewDelay returns a new delay manager.
func NewDelay() *Delay {
	return &Delay{delay: make(map[string]time.Time)}
}

// GetExpiration gives the end time of the lock delay of a key. Only the
// leader checks it, not KVSLock, because the clocks of the servers differ.
func (d *Delay) GetExpiration(key string, entMeta *acl.EnterpriseMeta) time.Time {
	d.lock.RLock()
	expires := d.delay[delayKey(key, entMeta)]
	d.lock.RUnlock()
	return expires
}

// delayKey gives the map key of a KV key. Two namespaces or two partitions
// can have the same KV key, so the map key has them too (ADR-0024,
// ADR-0025).
func delayKey(key string, entMeta *acl.EnterpriseMeta) string {
	return strings.ToLower(entMeta.PartitionOrDefault()) + null + strings.ToLower(entMeta.NamespaceOrDefault()) + null + key
}

// SetExpiration sets the end time of the lock delay of a key to now plus
// delay.
func (d *Delay) SetExpiration(key string, now time.Time, delay time.Duration, entMeta *acl.EnterpriseMeta) {
	d.lock.Lock()
	defer d.lock.Unlock()

	mapKey := delayKey(key, entMeta)
	d.delay[mapKey] = now.Add(delay)
	time.AfterFunc(delay, func() {
		d.lock.Lock()
		delete(d.delay, mapKey)
		d.lock.Unlock()
	})
}
