// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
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
	// delay maps each key to the end time of its delay.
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
func (d *Delay) GetExpiration(key string, _ *acl.EnterpriseMeta) time.Time {
	d.lock.RLock()
	expires := d.delay[key]
	d.lock.RUnlock()
	return expires
}

// SetExpiration sets the end time of the lock delay of a key to now plus
// delay.
func (d *Delay) SetExpiration(key string, now time.Time, delay time.Duration, _ *acl.EnterpriseMeta) {
	d.lock.Lock()
	defer d.lock.Unlock()

	d.delay[key] = now.Add(delay)
	time.AfterFunc(delay, func() {
		d.lock.Lock()
		delete(d.delay, key)
		d.lock.Unlock()
	})
}
