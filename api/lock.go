// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultLockSessionName is the session name of a lock that has no
	// session name in its options.
	DefaultLockSessionName = "OpenMiso API Lock"

	// DefaultLockSessionTTL is the session TTL of a new lock that has no
	// session. The session has no other health check.
	DefaultLockSessionTTL = "15s"

	// DefaultLockWaitTime is the maximum time that one query for the lock
	// waits. It is also the shortest time that a stop of a lock request takes.
	DefaultLockWaitTime = 15 * time.Second

	// DefaultLockRetryTime is the time to wait after a failed lock request,
	// before the next try. While a lock delay applies, this wait prevents a fast
	// loop of tries.
	DefaultLockRetryTime = 5 * time.Second

	// DefaultMonitorRetryTime is the time to wait after a failed monitor read
	// of a lock or a semaphore (response code 500). The monitor then keeps the
	// lock through a short outage. MonitorRetries in the options sets the
	// number of retries. Its default is 0, which turns this function off.
	DefaultMonitorRetryTime = 2 * time.Second

	// LockFlagValue is the flag value of a key that a lock uses. A conflict
	// with a semaphore shows as a different flag value.
	LockFlagValue = 0x2ddccbc058a50c18
)

var (
	// ErrLockHeld is the error of a lock request when this Lock holds the lock.
	ErrLockHeld = errors.New("Lock already held") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrLockNotHeld is the error of an unlock when the lock is not held.
	ErrLockNotHeld = errors.New("Lock not held") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrLockInUse is the error of a destroy when the lock is in use.
	ErrLockInUse = errors.New("Lock in use") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrLockConflict is the error when the flags of the lock key do not
	// agree with a lock.
	ErrLockConflict = errors.New("Existing key does not match lock use") //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023). semscope: allow(NASA-P10-06) an exported sentinel error.
)

// Lock does a leader election on the client side. It uses the algorithm of
// https://www.consul.io/docs/guides/leader-election.html.
type Lock struct {
	c    *Client
	opts *LockOptions

	isHeld       bool
	sessionRenew chan struct{}
	lockSession  string
	mu           sync.Mutex
}

// LockOptions holds the options of a Lock.
type LockOptions struct {
	Key              string        // Required. The token must have write permission
	Value            []byte        // Optional, value to associate with the lock
	Session          string        // Optional, created if not specified
	SessionOpts      *SessionEntry // Optional, options of the session that the lock makes
	SessionName      string        // Optional, defaults to DefaultLockSessionName (SessionOpts replaces it)
	SessionTTL       string        // Optional, defaults to DefaultLockSessionTTL (SessionOpts replaces it)
	MonitorRetries   int           // Optional, defaults to 0 which means no retries
	MonitorRetryTime time.Duration // Optional, defaults to DefaultMonitorRetryTime
	LockWaitTime     time.Duration // Optional, defaults to DefaultLockWaitTime
	LockTryOnce      bool          // Optional, defaults to false which means try forever
	LockDelay        time.Duration // Optional, defaults to 15s
	Namespace        string        `json:",omitempty"` // Optional, defaults to API client config, namespace of ACL token, or "default" namespace
}

// LockKey returns a lock on key. The lock can get and release the mutex.
// The token must have write permission on key.
func (c *Client) LockKey(key string) (*Lock, error) {
	opts := &LockOptions{
		Key: key,
	}
	return c.LockOpts(opts)
}

// LockOpts returns a lock with the options opts. The lock can get and
// release the mutex. The token must have write permission on the key.
func (c *Client) LockOpts(opts *LockOptions) (*Lock, error) {
	if opts.Key == "" {
		return nil, fmt.Errorf("missing key")
	}
	if opts.SessionName == "" {
		opts.SessionName = DefaultLockSessionName
	}
	if opts.SessionTTL == "" {
		opts.SessionTTL = DefaultLockSessionTTL
	} else {
		if _, err := time.ParseDuration(opts.SessionTTL); err != nil {
			return nil, fmt.Errorf("invalid SessionTTL: %w", err)
		}
	}
	if opts.MonitorRetryTime == 0 {
		opts.MonitorRetryTime = DefaultMonitorRetryTime
	}
	if opts.LockWaitTime == 0 {
		opts.LockWaitTime = DefaultLockWaitTime
	}
	l := &Lock{
		c:    c,
		opts: opts,
	}
	return l, nil
}

// Lock acquires the lock. It blocks until it holds the lock, or until stopCh
// closes. Close stopCh to stop the request.
//
// Lock returns a channel that closes when it loses the lock. The lock can go
// at any time, for example when the session becomes invalid, a request fails
// or an operator changes the key. Do not think that the lock stays until
// Unlock, unless the session has no health checks. Consul sessions prefer
// liveness to safety, so the application must accept the loss of the lock.
func (l *Lock) Lock(stopCh <-chan struct{}) (<-chan struct{}, error) {
	// Hold the mutex during the request.
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.isHeld {
		return nil, ErrLockHeld
	}

	wOpts := WriteOptions{
		Namespace: l.opts.Namespace,
	}

	// Make a session if the options have none.
	l.lockSession = l.opts.Session
	if l.lockSession == "" {
		s, err := l.createSession()
		if err != nil {
			return nil, fmt.Errorf("failed to create session: %w", err)
		}

		l.sessionRenew = make(chan struct{})
		l.lockSession = s

		session := l.c.Session()
		go renewSession(session, l.opts.SessionTTL, s, &wOpts, l.sessionRenew)

		// If the request does not get the lock, stop the session.
		defer func() {
			if !l.isHeld {
				close(l.sessionRenew)
				l.sessionRenew = nil
			}
		}()
	}

	held, err := l.waitForLock(stopCh, &wOpts)
	if err != nil || !held {
		return nil, err
	}

	// Monitor the lock, so that the caller knows when it loses the lock.
	leaderCh := make(chan struct{})
	go l.monitorLock(l.lockSession, leaderCh)

	l.isHeld = true
	return leaderCh, nil
}

// acquireStep is the result of one try to get a lock or a semaphore slot.
type acquireStep int

const (
	// stepRetry tells the caller to try again.
	stepRetry acquireStep = iota
	// stepHeld tells that the caller holds the lock.
	stepHeld
	// stepStopped tells that stopCh closed.
	stepStopped
)

// waitForLock tries to get the lock until it holds the lock, stopCh closes or
// the time of the one-shot mode ends. It returns true if it holds the lock.
func (l *Lock) waitForLock(stopCh <-chan struct{}, wOpts *WriteOptions) (bool, error) {
	kv := l.c.KV()
	qOpts := QueryOptions{
		WaitTime:  l.opts.LockWaitTime,
		Namespace: l.opts.Namespace,
	}

	start := time.Now()
	// semscope: allow(NASA-P10-02) the loop runs until it holds the lock, stopCh closes or the one-shot time ends.
	for attempts := 0; ; attempts++ {
		select {
		case <-stopCh:
			return false, nil
		default:
		}

		// The one-shot mode stops after the lock wait time.
		if l.opts.LockTryOnce && attempts > 0 {
			elapsed := time.Since(start)
			if elapsed > l.opts.LockWaitTime {
				return false, nil
			}

			// The query must not wait longer than the time that stays.
			qOpts.WaitTime = l.opts.LockWaitTime - elapsed
		}

		step, err := l.tryAcquire(kv, &qOpts, wOpts, stopCh)
		if err != nil {
			return false, err
		}
		if step != stepRetry {
			return step == stepHeld, nil
		}
	}
}

// tryAcquire does one try to get the lock. It sets the wait index of
// qOpts for the next try.
func (l *Lock) tryAcquire(kv *KV, qOpts *QueryOptions, wOpts *WriteOptions, stopCh <-chan struct{}) (acquireStep, error) {
	// Read the lock. The query blocks while another session holds it.
	pair, meta, err := kv.Get(l.opts.Key, qOpts)
	if err != nil {
		return stepRetry, fmt.Errorf("failed to read lock: %w", err)
	}
	if pair != nil && pair.Flags != LockFlagValue {
		return stepRetry, ErrLockConflict
	}
	if pair != nil && pair.Session == l.lockSession {
		return stepHeld, nil
	}
	if pair != nil && pair.Session != "" {
		qOpts.WaitIndex = meta.LastIndex
		return stepRetry, nil
	}

	locked, _, err := kv.Acquire(l.lockEntry(l.lockSession), wOpts)
	if err != nil {
		return stepRetry, fmt.Errorf("failed to acquire lock: %w", err)
	}
	if locked {
		return stepHeld, nil
	}

	// Find why the lock request failed.
	qOpts.WaitIndex = 0
	pair, meta, err = kv.Get(l.opts.Key, qOpts)
	if err != nil {
		return stepRetry, err
	}
	if pair != nil && pair.Session != "" {
		// Another session holds the lock, so the next query can wait for a change.
		qOpts.WaitIndex = meta.LastIndex
		return stepRetry, nil
	}

	// No session holds the lock, so a lock delay applies. Wait for a fixed
	// time.
	select {
	case <-time.After(DefaultLockRetryTime):
		return stepRetry, nil
	case <-stopCh:
		return stepStopped, nil
	}
}

// Unlock releases the lock. It returns ErrLockNotHeld if the lock is not held.
func (l *Lock) Unlock() error {
	// Hold the mutex during the release.
	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.isHeld {
		return ErrLockNotHeld
	}
	l.isHeld = false

	// Stop the renewal of the session.
	if l.sessionRenew != nil {
		defer func() {
			close(l.sessionRenew)
			l.sessionRenew = nil
		}()
	}

	// Get the lock entry, and clear the lock session.
	lockSession := l.lockSession
	ownSession := l.sessionRenew != nil
	lockEnt := l.lockEntry(lockSession)
	l.lockSession = ""

	kv := l.c.KV()
	w := WriteOptions{Namespace: l.opts.Namespace}

	_, _, err := kv.Release(lockEnt, &w)
	if err != nil {
		return fmt.Errorf("failed to release lock: %w", err)
	}
	if ownSession {
		return destroyOwnSession(l.c, lockSession, &w)
	}
	return nil
}

// destroyOwnSession destroys the session that a lock or a semaphore made. The
// renewal goroutine also destroys it, but later. A program that exits after
// the release can stop that goroutine first. Then the session stays until its
// TTL ends.
func destroyOwnSession(c *Client, id string, w *WriteOptions) error {
	if _, err := c.Session().Destroy(id, w); err != nil {
		return fmt.Errorf("failed to destroy the session %s: %w", id, err)
	}
	return nil
}

// Destroy removes the lock entry. A call is optional. Destroy fails if the
// lock is in use.
func (l *Lock) Destroy() error {
	// Hold the mutex during the destroy.
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.isHeld {
		return ErrLockHeld
	}

	// Read the lock.
	kv := l.c.KV()
	q := QueryOptions{Namespace: l.opts.Namespace}

	pair, _, err := kv.Get(l.opts.Key, &q)
	if err != nil {
		return fmt.Errorf("failed to read lock: %w", err)
	}

	// If the lock does not exist, there is nothing to do.
	if pair == nil {
		return nil
	}

	if pair.Flags != LockFlagValue {
		return ErrLockConflict
	}

	if pair.Session != "" {
		return ErrLockInUse
	}

	w := WriteOptions{Namespace: l.opts.Namespace}
	didRemove, _, err := kv.DeleteCAS(pair, &w)
	if err != nil {
		return fmt.Errorf("failed to remove lock: %w", err)
	}
	if !didRemove {
		return ErrLockInUse
	}
	return nil
}

// createSession makes a session that the lock manages.
func (l *Lock) createSession() (string, error) {
	session := l.c.Session()
	se := l.opts.SessionOpts
	if se == nil {
		se = &SessionEntry{
			Name:      l.opts.SessionName,
			TTL:       l.opts.SessionTTL,
			LockDelay: l.opts.LockDelay,
		}
	}
	w := WriteOptions{Namespace: l.opts.Namespace}
	id, _, err := session.Create(se, &w)
	if err != nil {
		return "", err
	}
	return id, nil
}

// lockEntry returns the KVPair of the lock.
func (l *Lock) lockEntry(session string) *KVPair {
	return &KVPair{
		Key:     l.opts.Key,
		Value:   l.opts.Value,
		Session: session,
		Flags:   LockFlagValue,
	}
}

// monitorLock monitors the lock in a goroutine. It closes stopCh when the
// session loses the lock.
func (l *Lock) monitorLock(session string, stopCh chan struct{}) {
	defer close(stopCh)
	kv := l.c.KV()
	opts := QueryOptions{
		RequireConsistent: true,
		Namespace:         l.opts.Namespace,
	}
	// semscope: allow(NASA-P10-02) the loop runs until the session loses the lock or a read fails.
	for {
		pair, meta, err := monitorRead(&opts, l.opts.MonitorRetries, l.opts.MonitorRetryTime,
			func() (*KVPair, *QueryMeta, error) { return kv.Get(l.opts.Key, &opts) })
		if err != nil || pair == nil || pair.Session != session {
			return
		}
		opts.WaitIndex = meta.LastIndex
	}
}

// monitorRead calls read. If read fails with an error that can go away, it
// tries again up to retries times, after a wait of retryTime. A retry starts
// a new query that does not block. So, when the server is available again,
// the count goes back to 0 at once.
func monitorRead[T any](opts *QueryOptions, retries int, retryTime time.Duration, read func() (T, *QueryMeta, error)) (T, *QueryMeta, error) { // semscope: allow(NASA-P10-09) the read function lets the lock and the semaphore share the retries.
	val, meta, err := read()
	for attempt := 0; attempt < retries && err != nil && IsRetryableError(err); attempt++ {
		time.Sleep(retryTime)
		opts.WaitIndex = 0
		val, meta, err = read()
	}
	return val, meta, err
}
