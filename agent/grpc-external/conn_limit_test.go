// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package external

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	"github.com/hashicorp/go-connlimit"

	"github.com/infrashift/openmiso/agent/consul/rate"
	"github.com/infrashift/openmiso/logging"
)

// readClosed reads until the server closes the connection. It returns nil
// when the server closes the connection before the deadline. The server can
// send data first, for example the HTTP/2 settings frame.
func readClosed(t *testing.T, conn net.Conn, deadline time.Duration) error {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(deadline)))
	_, err := io.Copy(io.Discard, conn)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return err
	}
	// A nil error is the end of the stream. A reset also shows that the
	// server closed the connection.
	return nil
}

// listenTCP returns a TCP listener on a free loopback port.
func listenTCP(t *testing.T) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	return l
}

// dialTCP opens a TCP connection to the address.
func dialTCP(t *testing.T, addr string) net.Conn {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { closeConn(t, conn) })
	return conn
}

// closeConn closes the connection and logs an error.
func closeConn(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.Close(); err != nil {
		t.Logf("close connection: %v", err)
	}
}

// TestLimitListener_MaxConnsPerClient checks that the listener closes a
// connection that is more than the limit of one client (CVE-2026-15972).
func TestLimitListener_MaxConnsPerClient(t *testing.T) {
	t.Parallel()

	inner := listenTCP(t)
	var limiter connlimit.Limiter
	limiter.SetConfig(connlimit.Config{MaxConnsPerClientIP: 1})
	l := LimitListener(inner, &limiter, logging.NewDiscard())
	t.Cleanup(func() {
		if closeErr := l.Close(); closeErr != nil {
			t.Logf("close listener: %v", closeErr)
		}
	})

	accepted := make(chan net.Conn, 2)
	go func() {
		for i := 0; i < 2; i++ {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}
			accepted <- conn
		}
	}()

	dialTCP(t, inner.Addr().String())
	firstServer := <-accepted

	// The second connection is more than the limit, so the server closes it.
	second := dialTCP(t, inner.Addr().String())
	require.NoError(t, readClosed(t, second, 5*time.Second))

	// When the first connection closes, the client can connect again.
	require.NoError(t, firstServer.Close())
	dialTCP(t, inner.Addr().String())
	select {
	case conn := <-accepted:
		require.NoError(t, conn.Close())
	case <-time.After(5 * time.Second):
		t.Fatal("the listener did not accept the connection in the limit")
	}
}

// TestNewServer_HandshakeTimeout checks that the server closes a connection
// that does not start the handshake before the timeout (CVE-2026-15972).
func TestNewServer_HandshakeTimeout(t *testing.T) {
	t.Parallel()

	srv := NewServer(logging.NewDiscard(), nil, nil, rate.NullRequestLimitsHandler(),
		keepalive.ServerParameters{}, grpc.ConnectionTimeout(200*time.Millisecond))
	l := listenTCP(t)
	go func() {
		if serveErr := srv.Serve(l); serveErr != nil {
			t.Logf("serve: %v", serveErr)
		}
	}()
	t.Cleanup(srv.Stop)

	conn := dialTCP(t, l.Addr().String())

	start := time.Now()
	require.NoError(t, readClosed(t, conn, 5*time.Second))
	require.Less(t, time.Since(start), 3*time.Second)
}
