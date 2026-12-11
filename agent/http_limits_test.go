// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/testrpc"
)

// chunkedBody hides the length of a reader, so that the request has no
// Content-Length and the server reads the body in chunks.
type chunkedBody struct {
	r io.Reader
}

func (c chunkedBody) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

// fixedLimit is a bodyLimiter with a constant limit.
type fixedLimit int64

func (f fixedLimit) requestBodyLimit() int64 {
	return int64(f)
}

func TestWithRequestLimits_DefaultHeaders(t *testing.T) {
	t.Parallel()

	next := http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadRequest)
		_, err := io.WriteString(resp, "<html><script>alert(1)</script></html>")
		require.NoError(t, err)
	})
	h := withRequestLimits(next, fixedLimit(16))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/kv/key", http.NoBody)
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)

	require.Equal(t, http.StatusBadRequest, resp.Code)
	require.Equal(t, defaultContentType, resp.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", resp.Header().Get("X-Content-Type-Options"))
}

func TestWithRequestLimits_HandlerContentTypeWins(t *testing.T) {
	t.Parallel()

	next := http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "application/json")
		_, err := io.WriteString(resp, "{}")
		require.NoError(t, err)
	})
	h := withRequestLimits(next, fixedLimit(16))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/agent/self", http.NoBody)
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)

	require.Equal(t, "application/json", resp.Header().Get("Content-Type"))
}

func TestWithRequestLimits_BodyLimit(t *testing.T) {
	t.Parallel()

	read := func(path string, size int) error {
		var readErr error
		next := http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
			_, readErr = io.Copy(io.Discard, req.Body)
		})
		h := withRequestLimits(next, fixedLimit(16))
		body := chunkedBody{r: strings.NewReader(strings.Repeat("x", size))}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, path, body)
		h.ServeHTTP(httptest.NewRecorder(), req)
		return readErr
	}

	t.Run("body at the limit", func(t *testing.T) {
		require.NoError(t, read("/v1/kv/key", 16))
	})
	t.Run("body above the limit", func(t *testing.T) {
		err := read("/v1/kv/key", 17)
		require.Error(t, err)
		require.True(t, isRequestTooLarge(err))
	})
	t.Run("snapshot restore has no limit", func(t *testing.T) {
		require.NoError(t, read(unlimitedBodyPath, 1024))
	})
}

func TestHTTPHandlers_RequestBodyLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, `
		limits {
			kv_max_value_size = 1024
		}
	`)
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")

	limit := a.srv.requestBodyLimit()
	require.Equal(t, minRequestBodyLimit, limit)

	put := func(t *testing.T, path string, body io.Reader, length int64) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, path, body)
		req.ContentLength = length
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		return resp
	}

	t.Run("KV value in chunks above kv_max_value_size", func(t *testing.T) {
		// CVE-2025-11374: without a Content-Length the old check let the
		// value through.
		body := chunkedBody{r: bytes.NewReader(bytes.Repeat([]byte("x"), 2048))}
		resp := put(t, "/v1/kv/big", body, -1)
		require.Equal(t, http.StatusRequestEntityTooLarge, resp.Code)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/kv/big", http.NoBody)
		get := httptest.NewRecorder()
		a.srv.h.ServeHTTP(get, req)
		require.Equal(t, http.StatusNotFound, get.Code)
	})

	t.Run("KV value at kv_max_value_size", func(t *testing.T) {
		body := bytes.NewReader(bytes.Repeat([]byte("x"), 1024))
		resp := put(t, "/v1/kv/fits", body, 1024)
		require.Equal(t, http.StatusOK, resp.Code)
	})

	t.Run("event payload above the limit", func(t *testing.T) {
		// CVE-2025-11375: the event endpoint copied the full body.
		size := limit + 1
		body := bytes.NewReader(bytes.Repeat([]byte("x"), int(size)))
		resp := put(t, "/v1/event/fire/test", body, size)
		require.Equal(t, http.StatusRequestEntityTooLarge, resp.Code)
	})

	t.Run("catalog register above the limit", func(t *testing.T) {
		// CVE-2026-105626: the handler decoded the body before the ACL check.
		size := limit + 1
		payload := `{"Node":"n1","Address":"127.0.0.1","NodeMeta":{"k":"` +
			strings.Repeat("x", int(size)) + `"}}`
		resp := put(t, "/v1/catalog/register", chunkedBody{r: strings.NewReader(payload)}, -1)
		require.GreaterOrEqual(t, resp.Code, http.StatusBadRequest)
		require.Less(t, resp.Code, http.StatusInternalServerError)
	})

	t.Run("error body is plain text", func(t *testing.T) {
		// CVE-2024-10086: an error that repeats the input must not become
		// text/html.
		path := "/v1/agent/service/%3Cscript%3Ealert(1)%3C%2Fscript%3E"
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusNotFound, resp.Code)
		require.Contains(t, resp.Body.String(), "<script>")
		require.Equal(t, defaultContentType, resp.Header().Get("Content-Type"))
		require.Equal(t, "nosniff", resp.Header().Get("X-Content-Type-Options"))
	})
}
