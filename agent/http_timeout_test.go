// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/go-connlimit"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/config"
)

// TestAgent_HTTPReadHeaderTimeout checks that the server closes a connection
// without complete headers, and that a slow handler gets no limit.
func TestAgent_HTTPReadHeaderTimeout(t *testing.T) {
	t.Parallel()
	a := &Agent{httpConnLimiter: connlimit.Limiter{}}
	a.configPtr.Store(&config.RuntimeConfig{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-time.After(1500 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	})
	server, err := a.newHTTPServer("http", "", handler, nil)
	require.NoError(t, err)
	require.Equal(t, httpReadHeaderTimeout, server.ReadHeaderTimeout)

	a.config().HTTPSHandshakeTimeout = 20 * time.Second
	secure, err := a.newHTTPServer("https", "", handler, &tls.Config{MinVersion: tls.VersionTLS12})
	require.NoError(t, err)
	require.Equal(t, 20*time.Second, secure.ReadHeaderTimeout)

	server.ReadHeaderTimeout = time.Second
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	t.Cleanup(func() {
		require.NoError(t, server.Close())
		require.ErrorIs(t, <-served, http.ErrServerClosed)
	})

	for text, status := range map[string]string{
		"GET / HTTP/1.1\r\nHost: a\r\n\r\n": "204",
		"GET / HTTP/1.1\r\nHost: a\r\n":     "",
	} {
		conn, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", listener.Addr().String())
		require.NoError(t, dialErr)
		require.NoError(t, conn.SetDeadline(time.Now().Add(20*time.Second)))
		_, err = conn.Write([]byte(text))
		require.NoError(t, err)
		answer := make([]byte, 64)
		n, readErr := conn.Read(answer)
		if status == "" {
			require.Error(t, readErr)
			require.NotErrorIs(t, readErr, os.ErrDeadlineExceeded)
			require.Zero(t, n)
		} else {
			require.NoError(t, readErr)
			require.Contains(t, string(answer[:n]), status)
		}
		require.NoError(t, conn.Close())
	}
}
