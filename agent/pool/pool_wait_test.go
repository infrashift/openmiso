// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pool

import (
	"errors"
	"io"
	"log"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestConnPool_WaiterGetsLeadDialError checks that a caller that waits for the
// dial of another caller gets the dial error. Before, the second caller got
// only "lead thread didn't get connection", without the cause, for example a
// TLS error.
func TestConnPool_WaiterGetsLeadDialError(t *testing.T) {
	t.Parallel()

	p := &ConnPool{
		Logger:     log.New(io.Discard, "", 0),
		MaxTime:    time.Minute,
		MaxStreams: 4,
		Datacenter: "dc1",
	}
	t.Cleanup(func() { require.NoError(t, p.Shutdown()) })
	p.once.Do(p.init)

	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8300}
	key := connPoolKey("dc1", "server-0", addr)

	// Start a dial as a lead thread does.
	attempt := &dialAttempt{done: make(chan struct{})}
	p.Lock()
	p.limiter[key] = attempt
	p.Unlock()

	errCh := make(chan error, 1)
	go func() {
		_, err := p.acquire("dc1", "server-0", addr)
		errCh <- err
	}()

	dialErr := errors.New("remote error: tls: bad certificate")
	attempt.err = dialErr
	close(attempt.done)

	select {
	case err := <-errCh:
		require.ErrorIs(t, err, dialErr)
		require.ErrorContains(t, err, "lead thread didn't get connection")
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting caller did not return")
	}
}
