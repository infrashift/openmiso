// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/stretchr/testify/require"
)

func createTestLock(t *testing.T, c *Client, key string) (*Lock, *Session) {
	t.Helper()
	session := c.Session()

	se := &SessionEntry{
		Name:     DefaultLockSessionName,
		TTL:      DefaultLockSessionTTL,
		Behavior: SessionBehaviorDelete,
	}
	id, _, err := session.CreateNoChecks(se, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	opts := &LockOptions{
		Key:         key,
		Session:     id,
		SessionName: se.Name,
		SessionTTL:  se.TTL,
	}
	lock, err := c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	return lock, session
}

func TestAPI_LockLockUnlock(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	lock, session := createTestLock(t, c, "test/lock")
	defer destroySession(t, session, lock.opts.Session)

	// The first unlock must fail.
	err := lock.Unlock()
	if !errors.Is(err, ErrLockNotHeld) {
		t.Fatalf("err: %v", err)
	}

	// This request must succeed.
	leaderCh, err := lock.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if leaderCh == nil {
		t.Fatalf("not leader")
	}

	// A second request must fail.
	_, err = lock.Lock(nil)
	if !errors.Is(err, ErrLockHeld) {
		t.Fatalf("err: %v", err)
	}

	// This lock must be the leader now.
	select {
	case <-leaderCh:
		t.Fatalf("should be leader")
	default:
	}

	// The first unlock must succeed.
	err = lock.Unlock()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// A second release must fail.
	err = lock.Unlock()
	if !errors.Is(err, ErrLockNotHeld) {
		t.Fatalf("err: %v", err)
	}

	// The lock must lose the leadership.
	select {
	case <-leaderCh:
	case <-time.After(time.Second):
		t.Fatalf("should not be leader")
	}
}

func TestAPI_LockForceInvalidate(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	retry.Run(t, func(r *retry.R) {
		lock, session := createTestLock(t, c, "test/lock")
		defer destroySession(t, session, lock.opts.Session)

		// This request must succeed.
		leaderCh, err := lock.Lock(nil)
		if err != nil {
			r.Fatalf("err: %v", err)
		}
		if leaderCh == nil {
			r.Fatalf("not leader")
		}
		defer func() { require.NoError(t, lock.Unlock()) }()

		go func() {
			// Destroy the session. This simulates an operator or a failed
			// health check.
			session := c.Session()
			if _, err := session.Destroy(lock.lockSession, nil); err != nil {
				t.Errorf("err: %v", err)
			}
		}()

		// The holder must lose its hold.
		select {
		case <-leaderCh:
		case <-time.After(time.Second):
			r.Fatalf("should not be leader")
		}
	})
}

func TestAPI_LockDeleteKey(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	// An old fault let the request succeed with a low index and fail with a
	// high index. The loop increases the index past that range.
	for i := 0; i < 10; i++ {
		func() {
			lock, session := createTestLock(t, c, "test/lock")
			defer destroySession(t, session, lock.opts.Session)

			// This request must succeed.
			leaderCh, err := lock.Lock(nil)
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if leaderCh == nil {
				t.Fatalf("not leader")
			}
			defer func() { require.NoError(t, lock.Unlock()) }()

			go func() {
				// Delete the key. This simulates a change by an operator.
				kv := c.KV()
				if _, err := kv.Delete("test/lock", nil); err != nil {
					t.Errorf("err: %v", err)
				}
			}()

			// The holder must lose its hold.
			select {
			case <-leaderCh:
			case <-time.After(10 * time.Second):
				t.Fatalf("should not be leader")
			}
		}()
	}
}

func TestAPI_LockContend(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	wg := &sync.WaitGroup{}
	acquired := make([]bool, 3)
	for idx := range acquired {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			lock, session := createTestLock(t, c, "test/lock")
			defer destroySession(t, session, lock.opts.Session)

			// The goroutines contend. Each one must get the lock at some time.
			leaderCh, err := lock.Lock(nil)
			if err != nil {
				t.Errorf("err: %v", err)
				return
			}
			if leaderCh == nil {
				t.Errorf("not leader")
				return
			}
			defer func() { require.NoError(t, lock.Unlock()) }()
			log.Printf("Contender %d acquired", idx)

			// Set acquired and then leave
			acquired[idx] = true
		}(idx)
	}

	// Wait until all the goroutines stop.
	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	// Wait for everybody to get a turn
	select {
	case <-doneCh:
	case <-time.After(3 * DefaultLockRetryTime):
		t.Fatalf("timeout")
	}

	for idx, did := range acquired {
		if !did {
			t.Fatalf("contender %d never acquired", idx)
		}
	}
}

func TestAPI_LockDestroy(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	lock, session := createTestLock(t, c, "test/lock")
	defer destroySession(t, session, lock.opts.Session)

	// This request must succeed.
	leaderCh, err := lock.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if leaderCh == nil {
		t.Fatalf("not leader")
	}

	// Destroy must fail.
	if err = lock.Destroy(); !errors.Is(err, ErrLockHeld) {
		t.Fatalf("err: %v", err)
	}

	// The unlock must succeed.
	err = lock.Unlock()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Get the lock with a different Lock value.
	l2, session := createTestLock(t, c, "test/lock")
	defer destroySession(t, session, lock.opts.Session)

	// This request must succeed.
	leaderCh, err = l2.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if leaderCh == nil {
		t.Fatalf("not leader")
	}

	// Destroy must fail again.
	if err = lock.Destroy(); !errors.Is(err, ErrLockInUse) {
		t.Fatalf("err: %v", err)
	}

	// The unlock must succeed.
	err = l2.Unlock()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Destroy must succeed.
	err = lock.Destroy()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// A second destroy must succeed.
	err = l2.Destroy()
	if err != nil {
		t.Fatalf("err: %v", err)
	}
}

func TestAPI_LockConflict(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)

	sema, session := createTestSemaphore(t, c, "test/lock/", 2)
	defer destroySession(t, session, sema.opts.Session)

	// This request must succeed.
	lockCh, err := sema.Acquire(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if lockCh == nil {
		t.Fatalf("not hold")
	}
	defer func() { require.NoError(t, sema.Release()) }()

	lock, session := createTestLock(t, c, "test/lock/.lock")
	defer destroySession(t, session, lock.opts.Session)

	// The lock must fail because of the semaphore.
	_, err = lock.Lock(nil)
	if !errors.Is(err, ErrLockConflict) {
		t.Fatalf("err: %v", err)
	}

	// The lock must fail because of the semaphore.
	err = lock.Destroy()
	if !errors.Is(err, ErrLockConflict) {
		t.Fatalf("err: %v", err)
	}
}

func TestAPI_LockReclaimLock(t *testing.T) {
	t.Parallel()
	c, s := makeClientWithoutConnect(t)

	s.WaitForSerfCheck(t)

	session, _, err := c.Session().Create(&SessionEntry{}, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	lock, err := c.LockOpts(&LockOptions{Key: "test/lock", Session: session})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// This request must succeed.
	leaderCh, err := lock.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if leaderCh == nil {
		t.Fatalf("not leader")
	}
	defer func() { require.NoError(t, lock.Unlock()) }()

	l2, err := c.LockOpts(&LockOptions{Key: "test/lock", Session: session})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	reclaimed := make(chan (<-chan struct{}), 1)
	go func() {
		l2Ch, lerr := l2.Lock(nil)
		if lerr != nil {
			t.Errorf("not locked: %v", lerr)
		}
		reclaimed <- l2Ch
	}()

	// The second Lock value must get the lock again.
	var leader2Ch <-chan struct{}

	select {
	case leader2Ch = <-reclaimed:
	case <-time.After(time.Second):
		t.Fatalf("should have locked")
	}

	// The unlock must succeed.
	err = l2.Unlock()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Both locks must see the unlock.
	select {
	case <-leader2Ch:
	case <-time.After(time.Second):
		t.Fatalf("should not be leader")
	}

	select {
	case <-leaderCh:
	case <-time.After(time.Second):
		t.Fatalf("should not be leader")
	}
}

func TestAPI_LockMonitorRetry(t *testing.T) {
	t.Parallel()
	raw, s := makeClientWithoutConnect(t)

	s.WaitForSerfCheck(t)

	// Set up a server that always responds with 500 errors.
	failer := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}
	outage := httptest.NewServer(http.HandlerFunc(failer))
	defer outage.Close()

	// Start a reverse proxy. It sends some requests to the 500 server, and
	// it sends all the other requests to the real server.
	var mutex sync.Mutex
	failures := 0
	rewrite := func(pr *httputil.ProxyRequest) {
		mutex.Lock()
		defer mutex.Unlock()

		pr.Out.URL.Scheme = "http"
		if failures > 0 && pr.In.Method == http.MethodGet && strings.Contains(pr.In.URL.Path, "/v1/kv/test/lock") {
			pr.Out.URL.Host = outage.URL[7:] // Strip off "http://".
			failures--
		} else {
			pr.Out.URL.Host = raw.config.Address
		}
	}
	proxy := httptest.NewServer(&httputil.ReverseProxy{Rewrite: rewrite})
	defer proxy.Close()

	// Make another client that points at the proxy instead of the real
	// Consul server.
	config := raw.config
	config.Address = proxy.URL[7:] // Strip off "http://".
	c, err := NewClient(&config)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Set up a lock with retries enabled.
	opts := &LockOptions{
		Key:            "test/lock",
		SessionTTL:     "60s",
		MonitorRetries: 3,
	}
	lock, err := c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Make sure the default got set.
	if lock.opts.MonitorRetryTime != DefaultMonitorRetryTime {
		t.Fatalf("bad: %d", lock.opts.MonitorRetryTime)
	}

	// Now set a custom time for the test.
	opts.MonitorRetryTime = 250 * time.Millisecond
	lock, err = c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if lock.opts.MonitorRetryTime != 250*time.Millisecond {
		t.Fatalf("bad: %d", lock.opts.MonitorRetryTime)
	}

	// The lock request must succeed.
	leaderCh, err := lock.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if leaderCh == nil {
		t.Fatalf("not leader")
	}

	// Change the key with the raw client. The monitor then reads the lock
	// again. This time the proxy returns errors for some responses.
	mutex.Lock()
	failures = 2
	mutex.Unlock()
	pair, _, err := raw.KV().Get("test/lock", &QueryOptions{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	pair.Value = []byte{1}
	if _, err := raw.KV().Put(pair, &WriteOptions{}); err != nil {
		t.Fatalf("err: %v", err)
	}
	time.Sleep(5 * opts.MonitorRetryTime)

	// The lock must stay the leader.
	select {
	case <-leaderCh:
		t.Fatalf("should be leader")
	default:
	}

	// Now return more errors than the retries.
	mutex.Lock()
	failures = 10
	mutex.Unlock()
	pair.Value = []byte{2}
	if _, err := raw.KV().Put(pair, &WriteOptions{}); err != nil {
		t.Fatalf("err: %v", err)
	}
	time.Sleep(5 * opts.MonitorRetryTime)

	// The lock must lose the leadership.
	select {
	case <-leaderCh:
	case <-time.After(time.Second):
		t.Fatalf("should not be leader")
	}
}

func TestAPI_LockOneShot(t *testing.T) {
	t.Parallel()
	c, s := makeClientWithoutConnect(t)

	s.WaitForSerfCheck(t)

	// Set up a lock as a one-shot.
	opts := &LockOptions{
		Key:         "test/lock",
		LockTryOnce: true,
	}
	lock, err := c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Make sure the default got set.
	if lock.opts.LockWaitTime != DefaultLockWaitTime {
		t.Fatalf("bad: %d", lock.opts.LockWaitTime)
	}

	// Now set a custom time for the test.
	opts.LockWaitTime = 250 * time.Millisecond
	lock, err = c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if lock.opts.LockWaitTime != 250*time.Millisecond {
		t.Fatalf("bad: %d", lock.opts.LockWaitTime)
	}

	// The lock request must succeed.
	ch, err := lock.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ch == nil {
		t.Fatalf("not leader")
	}

	// Now try with another session.
	contender, err := c.LockOpts(opts)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	start := time.Now()
	ch, err = contender.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ch != nil {
		t.Fatalf("should not be leader")
	}
	diff := time.Since(start)
	if diff < contender.opts.LockWaitTime || diff > 2*contender.opts.LockWaitTime {
		t.Fatalf("time out of bounds: %9.6f", diff.Seconds())
	}

	// Unlock and then make sure the contender can get it.
	if err = lock.Unlock(); err != nil {
		t.Fatalf("err: %v", err)
	}
	ch, err = contender.Lock(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ch == nil {
		t.Fatalf("should be leader")
	}
}

// TestAPI_ReleaseDestroysOwnSession verifies that Unlock and Release destroy
// the session that the lock or the semaphore made. Before, the renewal
// goroutine destroyed it later, so a program that exited at once left the
// session until its TTL ended.
func TestAPI_ReleaseDestroysOwnSession(t *testing.T) {
	t.Parallel()
	c, _ := makeClientWithoutConnect(t)
	session := c.Session()

	lock, err := c.LockKey("test/own-session-lock")
	require.NoError(t, err)
	_, err = lock.Lock(nil)
	require.NoError(t, err)
	lockID := lock.lockSession
	require.NotEmpty(t, lockID)
	require.NoError(t, lock.Unlock())
	entry, _, err := session.Info(lockID, nil)
	require.NoError(t, err)
	require.Nil(t, entry, "the lock session must not exist after Unlock")

	sema, err := c.SemaphorePrefix("test/own-session-sema", 1)
	require.NoError(t, err)
	_, err = sema.Acquire(nil)
	require.NoError(t, err)
	semaID := sema.lockSession
	require.NotEmpty(t, semaID)
	require.NoError(t, sema.Release())
	entry, _, err = session.Info(semaID, nil)
	require.NoError(t, err)
	require.Nil(t, entry, "the semaphore session must not exist after Release")
}
