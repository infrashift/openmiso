// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/infrashift/openmiso/api"
)

const (
	// saveTimeout is the maximum time of one snapshot.
	saveTimeout = 30 * time.Minute

	// maxRetryWait is the maximum time before a new try after a failure.
	maxRetryWait = time.Minute

	// lockMonitorRetries is the number of failed reads of the lock key that
	// the agent accepts before it releases the lock.
	lockMonitorRetries = 3
)

// runner takes the snapshots.
type runner struct {
	client  *api.Client
	logger  *slog.Logger
	store   *localStore
	service *catalogService
	cfg     snapshotSettings
	stale   bool
}

// retryWait is the time before a new try after a failure.
func (r *runner) retryWait() time.Duration {
	return min(r.cfg.Interval, maxRetryWait)
}

// snapshot takes one snapshot, stores it, and then deletes the oldest ones.
func (r *runner) snapshot(ctx context.Context) (text string, err error) {
	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	options := (&api.QueryOptions{AllowStale: r.stale}).WithContext(ctx)
	body, meta, err := r.client.Snapshot().Save(options) //nolint:contextcheck // the options hold the context.
	if err != nil {
		return "", fmt.Errorf("get the snapshot: %w", err)
	}
	defer func() { err = errors.Join(err, body.Close()) }()
	id, err := r.store.save(time.Now(), body)
	if err != nil {
		return "", fmt.Errorf("store the snapshot: %w", err)
	}
	r.logger.Info("Saved snapshot", "id", id, "index", meta.LastIndex)
	deleted, err := r.store.prune(time.Now(), r.cfg.Retain)
	if deleted > 0 {
		r.logger.Info("Deleted old snapshots", "count", deleted)
	}
	if err != nil {
		return "", fmt.Errorf("delete the old snapshots: %w", err)
	}
	return fmt.Sprintf("Saved snapshot %d at index %d.", id, meta.LastIndex), nil
}

// run takes snapshots on the schedule until ctx ends. Only the holder of the
// lock takes them.
func (r *runner) run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.service.run(ctx)
	}()
	for ctx.Err() == nil {
		if err := r.holdLock(ctx); err != nil {
			r.logger.Error("Failed to use the lock", "key", r.cfg.LockKey, "error", err)
		}
		// Another agent can get the lock in this time.
		sleep(ctx, r.retryWait())
	}
	wg.Wait()
}

// holdLock waits for the lock, and takes snapshots while this agent holds it.
func (r *runner) holdLock(ctx context.Context) (err error) {
	lock, err := r.client.LockOpts(&api.LockOptions{
		Key: r.cfg.LockKey, SessionName: "miso snapshot agent", MonitorRetries: lockMonitorRetries,
	})
	if err != nil {
		return err
	}
	r.logger.Info("Waiting for the lock", "key", r.cfg.LockKey)
	lost, err := lock.Lock(ctx.Done()) //nolint:contextcheck // the channel of the context stops the request.
	if err != nil || lost == nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }() //nolint:contextcheck // the release occurs after the end of the context.

	r.logger.Info("The agent holds the lock", "key", r.cfg.LockKey)
	r.service.setHolder(true)
	defer r.service.setHolder(false)
	holdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		select {
		case <-lost:
			r.logger.Warn("The agent lost the lock", "key", r.cfg.LockKey)
		case <-holdCtx.Done():
		}
	}()
	r.schedule(holdCtx)
	return nil
}

// schedule takes a snapshot in each interval. It returns when ctx ends, or after
// MaxFailures consecutive failures.
func (r *runner) schedule(ctx context.Context) {
	failures := 0
	wait := r.firstWait()
	for sleep(ctx, wait) {
		text, err := r.snapshot(ctx)
		if ctx.Err() != nil {
			return
		}
		r.service.setResult(text, err)
		if err == nil {
			failures, wait = 0, r.cfg.Interval
			continue
		}
		failures++
		r.logger.Error("Failed to take a snapshot", "failures", failures, "max", r.cfg.MaxFailures, "error", err)
		if failures >= r.cfg.MaxFailures {
			r.logger.Error("Too many failures. The agent releases the lock")
			return
		}
		wait = r.retryWait()
	}
}

// firstWait gives the time until the next snapshot. It uses the age of the
// newest snapshot, so that a restart does not make more snapshots.
func (r *runner) firstWait() time.Duration {
	newest, found, err := r.store.newest()
	if err != nil || !found {
		return 0 // The snapshot then shows the error.
	}
	return min(max(0, time.Until(newest.Add(r.cfg.Interval))), r.cfg.Interval)
}

// sleep waits for the time d. It returns false if ctx ends before that.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
