// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package wanfed

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestConnPool_CloseDuringReap checks that Close does not wait for the reaper
// while it holds the pool lock. Before the fix, a reaper that woke up at the
// same time as Close waited for the lock, and Close waited for the reaper. The
// agent shutdown then did not end.
func TestConnPool_CloseDuringReap(t *testing.T) {
	const runs = 200
	for range runs {
		p, err := newConnPoolWithReap(time.Minute, time.Microsecond)
		require.NoError(t, err)
		// Let the reaper run its loop, so that Close meets it in reapOnce.
		time.Sleep(time.Millisecond)

		done := make(chan error, 1)
		go func() { done <- p.Close() }()

		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not return: Close and the reaper wait for each other")
		}
	}
}
