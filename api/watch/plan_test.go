// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package watch

import (
	"testing"
	"time"
)

// noopWatcher returns the index after the last index, and the same value as
// a uint64. It does not send a query.
func noopWatcher(p *Plan) (BlockingParamVal, interface{}, error) {
	idx := WaitIndexVal(0)
	if i, ok := p.lastParamVal.(WaitIndexVal); ok {
		idx = i
	}
	return idx + 1, uint64(idx + 1), nil
}

// mustParseNoop returns a plan that uses noopWatcher.
func mustParseNoop(t *testing.T) *Plan {
	t.Helper()
	plan, err := Parse(makeParams(t, `{"type":"key", "key":"noop"}`))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	plan.Watcher = noopWatcher
	return plan
}

func TestRun_Stop(t *testing.T) {
	t.Parallel()
	plan := mustParseNoop(t)

	var expect uint64 = 1
	doneCh := make(chan struct{})
	plan.Handler = func(idx uint64, val interface{}) {
		if idx != expect {
			t.Errorf("Bad: %d %d", expect, idx)
		}
		if val != expect {
			t.Errorf("Bad: %d %d", expect, val)
		}
		if expect == 1 {
			close(doneCh)
		}
		expect++
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- plan.Run("127.0.0.1:8500")
	}()

	select {
	case <-doneCh:
		plan.Stop()

	case <-time.After(1 * time.Second):
		t.Fatalf("handler never ran")
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("err: %v", err)
		}

	case <-time.After(1 * time.Second):
		t.Fatalf("watcher didn't exit")
	}

	if expect == 1 {
		t.Fatalf("Bad: %d", expect)
	}
}

func TestRun_Stop_Hybrid(t *testing.T) {
	t.Parallel()
	plan := mustParseNoop(t)

	var expect uint64 = 1
	doneCh := make(chan struct{})
	plan.HybridHandler = func(blockParamVal BlockingParamVal, val interface{}) {
		idxVal, ok := blockParamVal.(WaitIndexVal)
		if !ok {
			t.Errorf("expected index-based watch")
			return
		}
		idx := uint64(idxVal)
		if idx != expect {
			t.Errorf("Bad: %d %d", expect, idx)
		}
		if val != expect {
			t.Errorf("Bad: %d %d", expect, val)
		}
		if expect == 1 {
			close(doneCh)
		}
		expect++
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- plan.Run("127.0.0.1:8500")
	}()

	select {
	case <-doneCh:
		plan.Stop()

	case <-time.After(1 * time.Second):
		t.Fatalf("handler never ran")
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("err: %v", err)
		}

	case <-time.After(1 * time.Second):
		t.Fatalf("watcher didn't exit")
	}

	if expect == 1 {
		t.Fatalf("Bad: %d", expect)
	}
}

func TestRunWithClientAndLogger_NilLogger(t *testing.T) {
	t.Parallel()
	plan := mustParseNoop(t)

	errCh := make(chan error, 1)
	go func() {
		errCh <- plan.RunWithClientAndLogger(nil, nil)
	}()

	plan.Stop()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("err: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("watcher didn't exit")
	}
}

// TestRun_BackoffLimit makes sure that the backoff stops at maxBackoffTime
// and does not overflow after many failures.
func TestRun_BackoffLimit(t *testing.T) {
	t.Parallel()
	cases := map[int]time.Duration{
		1:                      retryInterval,
		2:                      4 * retryInterval,
		maxBackoffFailures:     maxBackoffTime,
		maxBackoffFailures + 1: maxBackoffTime,
		50_000:                 maxBackoffTime,
	}
	for failures, want := range cases {
		if got := backoffTime(failures); got != want {
			t.Fatalf("failures %d: backoff %v, want %v", failures, got, want)
		}
	}
}

// TestMakeQueryOptions_StoppedPlan makes sure that a watcher can cancel its
// query when the plan stops before the query starts. Before the fix, the
// watcher called the nil cancelFunc of the plan and panicked.
func TestMakeQueryOptions_StoppedPlan(t *testing.T) {
	t.Parallel()
	plan := mustParseNoop(t)
	plan.Stop()

	opts, cancel := makeQueryOptionsWithContext(plan, false)
	cancel()
	if opts.Context().Err() == nil {
		t.Fatalf("the context of a stopped plan must be canceled")
	}
}
