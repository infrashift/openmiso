// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sync"
	"time"
)

const (
	// DefaultSemaphoreSessionName is the session name of a semaphore that has
	// no session name in its options.
	DefaultSemaphoreSessionName = "OpenMiso API Semaphore"

	// DefaultSemaphoreSessionTTL is the session TTL of a new semaphore that
	// has no session. The session has no other health check.
	DefaultSemaphoreSessionTTL = "15s"

	// DefaultSemaphoreWaitTime is the maximum time that one query for the
	// semaphore waits. It is also the shortest time that a stop of a request
	// takes.
	DefaultSemaphoreWaitTime = 15 * time.Second

	// DefaultSemaphoreKey is the key in the prefix that all the contenders
	// use to coordinate.
	DefaultSemaphoreKey = ".lock"

	// SemaphoreFlagValue is the flag value of a key that a semaphore uses. A
	// conflict with a lock shows as a different flag value.
	SemaphoreFlagValue = 0xe0f69a2baa414de0
)

var (
	// ErrSemaphoreHeld is the error of a request when this Semaphore has a slot.
	ErrSemaphoreHeld = errors.New("Semaphore already held") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrSemaphoreNotHeld is the error of a release when the semaphore is not
	// held.
	ErrSemaphoreNotHeld = errors.New("Semaphore not held") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrSemaphoreInUse is the error of a destroy when the semaphore is in use.
	ErrSemaphoreInUse = errors.New("Semaphore in use") // semscope: allow(NASA-P10-06) an exported sentinel error.

	// ErrSemaphoreConflict is the error when the flags of the semaphore key do
	// not agree with a semaphore.
	ErrSemaphoreConflict = errors.New("Existing key does not match semaphore use") //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023). semscope: allow(NASA-P10-06) an exported sentinel error.
)

// Semaphore is a distributed semaphore that uses the KV store.
type Semaphore struct {
	c    *Client
	opts *SemaphoreOptions

	isHeld       bool
	sessionRenew chan struct{}
	lockSession  string
	mu           sync.Mutex
}

// SemaphoreOptions holds the options of a Semaphore.
type SemaphoreOptions struct {
	Prefix            string        // Required. The token must have write permission
	Limit             int           // Required. It must be more than 0
	Value             []byte        // Optional, value to associate with the contender entry
	Session           string        // Optional, created if not specified
	SessionName       string        // Optional, defaults to DefaultLockSessionName
	SessionTTL        string        // Optional, defaults to DefaultLockSessionTTL
	MonitorRetries    int           // Optional, defaults to 0 which means no retries
	MonitorRetryTime  time.Duration // Optional, defaults to DefaultMonitorRetryTime
	SemaphoreWaitTime time.Duration // Optional, defaults to DefaultSemaphoreWaitTime
	SemaphoreTryOnce  bool          // Optional, defaults to false which means try forever
	Namespace         string        `json:",omitempty"` // Optional, defaults to API client config, namespace of ACL token, or "default" namespace
}

// semaphoreLock is the value of DefaultSemaphoreKey. The contenders use it
// to coordinate.
type semaphoreLock struct {
	// Limit is the maximum number of holders. All the holders must agree on
	// this value.
	Limit int

	// Holders is the set of the semaphore holders. It maps the session ID to
	// true.
	Holders map[string]bool
}

// SemaphorePrefix returns a Semaphore on the KV prefix with the limit limit.
// The token must have write permission on the prefix, and all contenders
// must use the same limit.
func (c *Client) SemaphorePrefix(prefix string, limit int) (*Semaphore, error) {
	opts := &SemaphoreOptions{
		Prefix: prefix,
		Limit:  limit,
	}
	return c.SemaphoreOpts(opts)
}

// SemaphoreOpts returns a Semaphore with the options opts. The token must
// have write permission on the prefix, and all contenders must use the same
// limit. If the options have no session, the semaphore makes one.
func (c *Client) SemaphoreOpts(opts *SemaphoreOptions) (*Semaphore, error) {
	if opts.Prefix == "" {
		return nil, fmt.Errorf("missing prefix")
	}
	if opts.Limit <= 0 {
		return nil, fmt.Errorf("semaphore limit must be positive")
	}
	if opts.SessionName == "" {
		opts.SessionName = DefaultSemaphoreSessionName
	}
	if opts.SessionTTL == "" {
		opts.SessionTTL = DefaultSemaphoreSessionTTL
	} else {
		if _, err := time.ParseDuration(opts.SessionTTL); err != nil {
			return nil, fmt.Errorf("invalid SessionTTL: %w", err)
		}
	}
	if opts.MonitorRetryTime == 0 {
		opts.MonitorRetryTime = DefaultMonitorRetryTime
	}
	if opts.SemaphoreWaitTime == 0 {
		opts.SemaphoreWaitTime = DefaultSemaphoreWaitTime
	}
	s := &Semaphore{
		c:    c,
		opts: opts,
	}
	return s, nil
}

// `Acquire` gets a slot in the semaphore. It blocks until it gets a slot,
// stopCh closes or an error occurs. Close stopCh to stop the request.
//
// The function returns a channel that closes when it loses the slot. The slot can
// go at any time, for example when the session becomes invalid, a request
// fails or an operator changes the key. Do not think that the slot stays
// until Release, unless the session has no health checks. Consul sessions
// prefer liveness to safety, so the application must accept the loss of the
// session.
//
//nolint:revive // exported: STE does not permit the public name, so it is in backticks (ADR-0023).
func (s *Semaphore) Acquire(stopCh <-chan struct{}) (<-chan struct{}, error) {
	// Hold the mutex during the request.
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isHeld {
		return nil, ErrSemaphoreHeld
	}

	// Make a session if the options have none.
	s.lockSession = s.opts.Session
	if s.lockSession == "" {
		sess, err := s.createSession()
		if err != nil {
			return nil, fmt.Errorf("failed to create session: %w", err)
		}

		s.sessionRenew = make(chan struct{})
		s.lockSession = sess
		session := s.c.Session()
		go renewSession(session, s.opts.SessionTTL, sess, nil, s.sessionRenew)

		// If the request does not get a slot, stop the session.
		defer func() {
			if !s.isHeld {
				close(s.sessionRenew)
				s.sessionRenew = nil
			}
		}()
	}

	// Make the contender entry.
	kv := s.c.KV()
	wOpts := WriteOptions{Namespace: s.opts.Namespace}

	made, _, err := kv.Acquire(s.contenderEntry(s.lockSession), &wOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to make contender entry: %w", err)
	}
	if !made {
		return nil, errors.New("failed to make contender entry")
	}

	held, err := s.waitForSlot(stopCh, &wOpts)
	if err != nil || !held {
		return nil, err
	}

	// Monitor the slot, so that the caller knows when it loses the slot.
	lockCh := make(chan struct{})
	go s.monitorLock(s.lockSession, lockCh)

	s.isHeld = true
	return lockCh, nil
}

// waitForSlot tries to get a slot until it has a slot, stopCh closes or the time of
// the one-shot mode ends. It returns true if it has a slot.
func (s *Semaphore) waitForSlot(stopCh <-chan struct{}, wOpts *WriteOptions) (bool, error) {
	kv := s.c.KV()
	qOpts := QueryOptions{
		WaitTime:  s.opts.SemaphoreWaitTime,
		Namespace: s.opts.Namespace,
	}

	start := time.Now()
	// semscope: allow(NASA-P10-02) the loop runs until it has a slot, stopCh closes or the one-shot time ends.
	for attempts := 0; ; attempts++ {
		select {
		case <-stopCh:
			return false, nil
		default:
		}

		// The one-shot mode stops after the semaphore wait time.
		if s.opts.SemaphoreTryOnce && attempts > 0 {
			elapsed := time.Since(start)
			if elapsed > s.opts.SemaphoreWaitTime {
				return false, nil
			}

			// The query must not wait longer than the time that stays.
			qOpts.WaitTime = s.opts.SemaphoreWaitTime - elapsed
		}

		step, err := s.tryAcquire(kv, &qOpts, wOpts)
		if err != nil {
			return false, err
		}
		if step == stepHeld {
			return true, nil
		}
	}
}

// tryAcquire does one try to get a slot. It sets the wait index of qOpts for
// the next try.
func (s *Semaphore) tryAcquire(kv *KV, qOpts *QueryOptions, wOpts *WriteOptions) (acquireStep, error) {
	pairs, meta, err := kv.List(s.opts.Prefix, qOpts)
	if err != nil {
		return stepRetry, fmt.Errorf("failed to read prefix: %w", err)
	}

	lockPair := s.findLock(pairs)
	if lockPair.Flags != SemaphoreFlagValue {
		return stepRetry, ErrSemaphoreConflict
	}
	lock, err := s.decodeLock(lockPair)
	if err != nil {
		return stepRetry, err
	}

	// All the holders must use the same limit.
	if lock.Limit != s.opts.Limit {
		return stepRetry, fmt.Errorf("semaphore limit conflict (lock: %d, local: %d)",
			lock.Limit, s.opts.Limit)
	}

	s.pruneDeadHolders(lock, pairs)

	// If the holders have all the slots, wait for a change.
	if len(lock.Holders) >= lock.Limit {
		qOpts.WaitIndex = meta.LastIndex
		return stepRetry, nil
	}

	// Add this session as a holder.
	lock.Holders[s.lockSession] = true
	newLock, err := s.encodeLock(lock, lockPair.ModifyIndex)
	if err != nil {
		return stepRetry, err
	}

	didSet, _, err := kv.CAS(newLock, wOpts)
	if err != nil {
		return stepRetry, fmt.Errorf("failed to update lock: %w", err)
	}
	if !didSet {
		// Another contender changed the lock first. Try again.
		return stepRetry, nil
	}
	return stepHeld, nil
}

// Release gives up the slot of the semaphore. It returns ErrSemaphoreNotHeld
// if the semaphore is not held.
func (s *Semaphore) Release() error {
	// Hold the mutex during the release.
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.isHeld {
		return ErrSemaphoreNotHeld
	}
	s.isHeld = false

	// Stop the renewal of the session.
	if s.sessionRenew != nil {
		defer func() {
			close(s.sessionRenew)
			s.sessionRenew = nil
		}()
	}

	// Get and clear the lock session.
	lockSession := s.lockSession
	ownSession := s.sessionRenew != nil
	s.lockSession = ""

	kv := s.c.KV()
	wOpts := WriteOptions{Namespace: s.opts.Namespace}
	if err := s.removeHolder(kv, lockSession, &wOpts); err != nil {
		return err
	}

	// Remove the contender entry.
	contenderKey := path.Join(s.opts.Prefix, lockSession)
	if _, err := kv.Delete(contenderKey, &wOpts); err != nil {
		return err
	}
	if ownSession {
		return destroyOwnSession(s.c, lockSession, &wOpts)
	}
	return nil
}

// removeHolder removes lockSession from the holders of the semaphore. If
// another contender changes the lock first, it reads the lock again.
func (s *Semaphore) removeHolder(kv *KV, lockSession string, wOpts *WriteOptions) error {
	key := path.Join(s.opts.Prefix, DefaultSemaphoreKey)
	qOpts := QueryOptions{Namespace: s.opts.Namespace}

	// semscope: allow(NASA-P10-02) the loop runs until the CAS succeeds, the session is not a holder or a request fails.
	for {
		pair, _, err := kv.Get(key, &qOpts)
		if err != nil {
			return err
		}
		if pair == nil {
			pair = &KVPair{}
		}
		lock, err := s.decodeLock(pair)
		if err != nil {
			return err
		}
		if _, ok := lock.Holders[lockSession]; !ok {
			return nil
		}

		// Write the lock without this session as a holder.
		delete(lock.Holders, lockSession)
		newLock, err := s.encodeLock(lock, pair.ModifyIndex)
		if err != nil {
			return err
		}
		didSet, _, err := kv.CAS(newLock, wOpts)
		if err != nil {
			return fmt.Errorf("failed to update lock: %w", err)
		}
		if didSet {
			return nil
		}
	}
}

// Destroy removes the semaphore entry. A call is optional. Destroy fails if
// the semaphore is in use.
func (s *Semaphore) Destroy() error {
	// Hold the mutex during the destroy.
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isHeld {
		return ErrSemaphoreHeld
	}

	kv := s.c.KV()

	q := QueryOptions{Namespace: s.opts.Namespace}
	pairs, _, err := kv.List(s.opts.Prefix, &q)
	if err != nil {
		return fmt.Errorf("failed to read prefix: %w", err)
	}

	// Find the lock pair. If it does not exist, there is nothing to do.
	lockPair := s.findLock(pairs)
	if lockPair.ModifyIndex == 0 {
		return nil
	}
	if lockPair.Flags != SemaphoreFlagValue {
		return ErrSemaphoreConflict
	}

	lock, err := s.decodeLock(lockPair)
	if err != nil {
		return err
	}

	s.pruneDeadHolders(lock, pairs)
	if len(lock.Holders) > 0 {
		return ErrSemaphoreInUse
	}

	w := WriteOptions{Namespace: s.opts.Namespace}
	didRemove, _, err := kv.DeleteCAS(lockPair, &w)
	if err != nil {
		return fmt.Errorf("failed to remove semaphore: %w", err)
	}
	if !didRemove {
		return ErrSemaphoreInUse
	}
	return nil
}

// createSession makes a session that the semaphore manages.
func (s *Semaphore) createSession() (string, error) {
	session := s.c.Session()
	se := &SessionEntry{
		Name:     s.opts.SessionName,
		TTL:      s.opts.SessionTTL,
		Behavior: SessionBehaviorDelete,
	}

	w := WriteOptions{Namespace: s.opts.Namespace}
	id, _, err := session.Create(se, &w)
	if err != nil {
		return "", err
	}
	return id, nil
}

// contenderEntry returns the KVPair of the contender.
func (s *Semaphore) contenderEntry(session string) *KVPair {
	return &KVPair{
		Key:     path.Join(s.opts.Prefix, session),
		Value:   s.opts.Value,
		Session: session,
		Flags:   SemaphoreFlagValue,
	}
}

// findLock returns the KVPair that the contenders use to coordinate.
func (s *Semaphore) findLock(pairs KVPairs) *KVPair {
	key := path.Join(s.opts.Prefix, DefaultSemaphoreKey)
	for _, pair := range pairs {
		if pair.Key == key {
			return pair
		}
	}
	return &KVPair{Flags: SemaphoreFlagValue}
}

// decodeLock decodes a semaphoreLock from a KV entry.
func (s *Semaphore) decodeLock(pair *KVPair) (*semaphoreLock, error) {
	// If there is no lock, return an empty lock.
	if pair == nil || pair.Value == nil {
		return &semaphoreLock{
			Limit:   s.opts.Limit,
			Holders: make(map[string]bool),
		}, nil
	}

	l := &semaphoreLock{}
	if err := json.Unmarshal(pair.Value, l); err != nil {
		return nil, fmt.Errorf("lock decoding failed: %w", err)
	}
	return l, nil
}

// encodeLock encodes a semaphoreLock into a KVPair for a PUT.
func (s *Semaphore) encodeLock(l *semaphoreLock, oldIndex uint64) (*KVPair, error) {
	enc, err := json.Marshal(l)
	if err != nil {
		return nil, fmt.Errorf("lock encoding failed: %w", err)
	}
	pair := &KVPair{
		Key:         path.Join(s.opts.Prefix, DefaultSemaphoreKey),
		Value:       enc,
		Flags:       SemaphoreFlagValue,
		ModifyIndex: oldIndex,
	}
	return pair, nil
}

// pruneDeadHolders removes the holders that have no live session.
func (s *Semaphore) pruneDeadHolders(lock *semaphoreLock, pairs KVPairs) {
	// Find the live holders.
	alive := make(map[string]struct{}, len(pairs))
	for _, pair := range pairs {
		if pair.Session != "" {
			alive[pair.Session] = struct{}{}
		}
	}

	// Remove the other holders.
	for holder := range lock.Holders {
		if _, ok := alive[holder]; !ok {
			delete(lock.Holders, holder)
		}
	}
}

// monitorLock monitors the slot in a goroutine. It closes stopCh when the
// session loses its slot.
func (s *Semaphore) monitorLock(session string, stopCh chan struct{}) {
	defer close(stopCh)
	kv := s.c.KV()
	opts := QueryOptions{
		RequireConsistent: true,
		Namespace:         s.opts.Namespace,
	}
	// semscope: allow(NASA-P10-02) the loop runs until the session loses its slot or a read fails.
	for {
		pairs, meta, err := monitorRead(&opts, s.opts.MonitorRetries, s.opts.MonitorRetryTime,
			func() (KVPairs, *QueryMeta, error) { return kv.List(s.opts.Prefix, &opts) })
		if err != nil {
			return
		}
		lock, err := s.decodeLock(s.findLock(pairs))
		if err != nil {
			return
		}
		s.pruneDeadHolders(lock, pairs)
		if _, ok := lock.Holders[session]; !ok {
			return
		}
		opts.WaitIndex = meta.LastIndex
	}
}
