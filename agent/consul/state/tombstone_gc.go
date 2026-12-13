// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"sync"
	"time"
)

// TombstoneGC records the tombstones, so that the leader can remove each
// tombstone after its TTL. During the TTL, a tombstone prevents a decrease
// of the index of a query. The GC removes old tombstones, so the storage
// has a limit. A longer TTL uses more storage.
//
// The tombstones fix a problem of a delete. When the store deletes the
// newest row of a KV prefix, the index of the prefix can decrease. A
// tombstone prevents this for the TTL.
type TombstoneGC struct {
	// ttl is the TTL of a tombstone.
	ttl time.Duration

	// granularity is the size of the time bins of the timers.
	granularity time.Duration

	// enabled tells whether the GC starts timers.
	enabled bool

	// expires maps an end time to the highest tombstone index that ends
	// at that time.
	expires map[time.Time]*expireInterval

	// expireCh sends each index that ends to the leader.
	expireCh chan uint64

	// mu protects enabled and expires.
	mu sync.Mutex
}

// expireInterval holds the highest index that ends in one time bin, and the
// timer of the bin.
type expireInterval struct {
	// maxIndex is the highest tombstone index to remove.
	maxIndex uint64

	// timer is the timer of this bin.
	timer *time.Timer
}

// NewTombstoneGC gives a TombstoneGC with a TTL and a granularity for the
// tombstones. A longer TTL gives the correct index for a longer time, but
// uses more storage. A smaller granularity gives more Raft transactions, and
// the GC occurs nearer to the end of the TTL.
func NewTombstoneGC(ttl, granularity time.Duration) (*TombstoneGC, error) {
	if ttl <= 0 || granularity <= 0 {
		return nil, fmt.Errorf("tombstone TTL and granularity must be positive")
	}

	t := &TombstoneGC{
		ttl:         ttl,
		granularity: granularity,
		expires:     make(map[time.Time]*expireInterval),
		expireCh:    make(chan uint64, 1),
	}
	return t, nil
}

// ExpireCh gives a channel that sends the next index to remove.
func (t *TombstoneGC) ExpireCh() <-chan uint64 {
	return t.expireCh
}

// SetEnabled starts or stops the tombstone GC. Only the leader enables it.
func (t *TombstoneGC) SetEnabled(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if enabled == t.enabled {
		return
	}

	// Stop all the timers and clear the bins.
	if !enabled {
		for _, exp := range t.expires {
			exp.timer.Stop()
		}
		t.expires = make(map[time.Time]*expireInterval)
	}

	t.enabled = enabled
}

// Hint tells the GC that the store deleted keys at the index. The GC then
// starts a timer to remove their tombstones.
func (t *TombstoneGC) Hint(index uint64) {
	expires := t.nextExpires()

	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.enabled {
		return
	}

	// When the bin has a timer, raise the index of the bin.
	exp, ok := t.expires[expires]
	if ok {
		if index > exp.maxIndex {
			exp.maxIndex = index
		}
		return
	}

	// Start a timer for the new bin.
	t.expires[expires] = &expireInterval{
		maxIndex: index,
		timer: time.AfterFunc(time.Until(expires), func() {
			t.expireTime(expires)
		}),
	}
}

// PendingExpiration reports whether the GC has a timer that did not end.
func (t *TombstoneGC) PendingExpiration() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return len(t.expires) > 0
}

// nextExpires gives the end time of the next bin. The bins keep the number of
// timers small.
func (t *TombstoneGC) nextExpires() time.Time {
	// Round(0) removes the monotonic clock value, so the time is a safe
	// map key. See upstream issue 3670.
	expires := time.Now().Add(t.ttl).Round(0)
	remain := expires.UnixNano() % int64(t.granularity)
	adj := expires.Add(t.granularity - time.Duration(remain))
	return adj
}

// purgeBin deletes a bin and gives its index. It gives 0 when the bin does
// not exist.
func (t *TombstoneGC) purgeBin(expires time.Time) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()

	// The GC can stop while this timer waits for the lock. Then the map
	// does not have the bin, and the function gives 0.
	exp, ok := t.expires[expires]
	if !ok {
		return 0
	}
	delete(t.expires, expires)
	return exp.maxIndex
}

// expireTime sends the index of the bin that ends at the time.
func (t *TombstoneGC) expireTime(expires time.Time) {
	// Hold the lock only to get the index. The send on the channel can
	// block, and the receiver can call Hint (see upstream issue 3700).
	if index := t.purgeBin(expires); index > 0 {
		t.expireCh <- index
	}
}
