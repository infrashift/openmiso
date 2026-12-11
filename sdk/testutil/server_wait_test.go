// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// startLateAPI starts an HTTP server that answers only after delay. It
// returns the port of the server.
func startLateAPI(t *testing.T, delay time.Duration) int {
	t.Helper()
	start := time.Now()
	var calls atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if time.Since(start) < delay {
			// Close the connection without a response, as an agent
			// that does not listen yet gives no response.
			hj, ok := w.(http.Hijacker)
			if !ok {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		_, _ = w.Write([]byte(`""`))
	})

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address is not TCP: %v", ln.Addr())
	}
	return addr.Port
}

func newWaitTestServer(port int, ready time.Duration) *TestServer {
	return &TestServer{
		Config: &TestServerConfig{
			Ports:        &TestPortConfig{HTTP: port},
			ReadyTimeout: ready,
		},
		HTTPClient: &http.Client{Timeout: time.Second},
	}
}

// TestWaitForAPI_SlowStart checks that waitForAPI waits for ReadyTimeout.
// Before the fix, it waited 2 seconds at most.
func TestWaitForAPI_SlowStart(t *testing.T) {
	port := startLateAPI(t, 2500*time.Millisecond)
	s := newWaitTestServer(port, 10*time.Second)
	if err := s.waitForAPI(); err != nil {
		t.Fatalf("waitForAPI: %v", err)
	}
}

// TestWaitForAPI_ReturnsAtFirstResponse checks that waitForAPI returns at the
// first response. Before the fix, it polled for 2 seconds in all cases.
func TestWaitForAPI_ReturnsAtFirstResponse(t *testing.T) {
	port := startLateAPI(t, 0)
	s := newWaitTestServer(port, 10*time.Second)
	start := time.Now()
	if err := s.waitForAPI(); err != nil {
		t.Fatalf("waitForAPI: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("waitForAPI took %s, want less than 1s", took)
	}
}

// TestWaitForAPI_Timeout checks that waitForAPI gives an error after
// ReadyTimeout when the API does not answer.
func TestWaitForAPI_Timeout(t *testing.T) {
	port := startLateAPI(t, time.Hour)
	s := newWaitTestServer(port, 500*time.Millisecond)
	if err := s.waitForAPI(); err == nil {
		t.Fatal("waitForAPI gave no error for an API that does not answer")
	}
}
