// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/testrpc"
)

func TestAgentConnectCARoots_oneCacheEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	// Disable peering, so that no roots watch fills the cache before the test.
	a := NewTestAgent(t, "peering { enabled = false }")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")
	testrpc.WaitForActiveCARoot(t, a.RPC, "dc1", nil)

	getRoots := func(t *testing.T, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/agent/connect/ca/roots", http.NoBody)
		req.Header.Add("X-Consul-Token", token)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, "body: %s", resp.Body.String())
		return resp
	}

	require.Equal(t, "MISS", getRoots(t, "first-random-token").Header().Get("X-Cache"))

	// CVE-2026-19015: a new token made a new cache entry. Now each token
	// uses the same entry.
	require.Equal(t, "HIT", getRoots(t, "second-random-token").Header().Get("X-Cache"))
}

func TestAgentConnectAuthorize_cacheOnlyLocalTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")

	authorize := func(t *testing.T, target string) *httptest.ResponseRecorder {
		t.Helper()
		args := &structs.ConnectAuthorizeRequest{
			Target:        target,
			ClientCertURI: connect.TestSpiffeIDService(t, "web").URI().String(),
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/agent/connect/authorize", jsonReader(args))
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, "body: %s", resp.Body.String())
		return resp
	}

	// CVE-2026-19014: each target name made a new cache entry. A target that
	// is not registered on this agent now does not use the cache.
	require.Equal(t, "MISS", authorize(t, "not-local").Header().Get("X-Cache"))
	require.Equal(t, "MISS", authorize(t, "not-local").Header().Get("X-Cache"))
}

func TestAgentConnect_useCacheFalse(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, `
		peering { enabled = false }
		http_config { use_cache = false }
	`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")
	testrpc.WaitForActiveCARoot(t, a.RPC, "dc1", nil)

	service := &structs.NodeService{ID: "db", Service: "db", Port: 8000}
	require.NoError(t, a.addServiceFromSource(service, nil, false, "", ConfigSourceLocal))

	// CVE-2026-19014 and CVE-2026-19015: the endpoints did not read
	// http_config.use_cache. Each request now goes to the server.
	for i := 0; i < 2; i++ {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/agent/connect/ca/roots", http.NoBody)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code)
		require.Equal(t, "MISS", resp.Header().Get("X-Cache"))

		args := &structs.ConnectAuthorizeRequest{
			Target:        "db",
			ClientCertURI: connect.TestSpiffeIDService(t, "web").URI().String(),
		}
		req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/agent/connect/authorize", jsonReader(args))
		resp = httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code)
		require.Equal(t, "MISS", resp.Header().Get("X-Cache"))
	}
}
