// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/testrpc"
)

// createLeafTestToken makes a policy with the rules and a token for it.
func createLeafTestToken(t *testing.T, a *TestAgent, name, rules string) string {
	t.Helper()
	policy := &structs.ACLPolicy{Name: name, Rules: rules}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/acl/policy", jsonReader(policy))
	req.Header.Add("X-Consul-Token", "root")
	resp := httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code, "body: %s", resp.Body.String())

	token := &structs.ACLToken{Policies: []structs.ACLTokenPolicyLink{{Name: name}}}
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/acl/token", jsonReader(token))
	req.Header.Add("X-Consul-Token", "root")
	resp = httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code, "body: %s", resp.Body.String())

	var out structs.ACLToken
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.NotEmpty(t, out.SecretID)
	return out.SecretID
}

func TestAgentConnectCALeafCert_aclCheckBeforeCache(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, TestACLConfig())
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	testrpc.WaitForActiveCARoot(t, a.RPC, "dc1", nil)

	reg := &structs.ServiceDefinition{
		ID:      "test-id",
		Name:    "test",
		Address: "127.0.0.1",
		Port:    8000,
		Check:   structs.CheckType{TTL: 15 * time.Second},
		Connect: &structs.ServiceConnect{},
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/agent/service/register", jsonReader(reg))
	req.Header.Add("X-Consul-Token", "root")
	resp := httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code, "body: %s", resp.Body.String())

	writeToken := createLeafTestToken(t, a, "leaf-write", `service "test" { policy = "write" }`)
	readToken := createLeafTestToken(t, a, "leaf-read", `service "test" { policy = "read" }`)

	getLeaf := func(t *testing.T, path, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
		if token != "" {
			req.Header.Add("X-Consul-Token", token)
		}
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		return resp
	}

	// The write token puts the certificate in the cache.
	first := getLeaf(t, "/v1/agent/connect/ca/leaf/test", writeToken)
	require.Equal(t, http.StatusOK, first.Code, "body: %s", first.Body.String())
	var issued structs.IssuedCert
	require.NoError(t, json.NewDecoder(first.Body).Decode(&issued))
	require.NotEmpty(t, issued.PrivateKeyPEM)

	// A query that waits for an index above 1 gets the cached value at once.
	// The read token and the anonymous token must not get it
	// (CVE-2026-105765).
	for _, token := range []string{readToken, ""} {
		resp := getLeaf(t, "/v1/agent/connect/ca/leaf/test?index=1", token)
		require.Equal(t, http.StatusForbidden, resp.Code, "body: %s", resp.Body.String())
		require.NotContains(t, resp.Body.String(), issued.PrivateKeyPEM)
	}

	// The write token still gets the cached certificate.
	again := getLeaf(t, "/v1/agent/connect/ca/leaf/test?index=1", writeToken)
	require.Equal(t, http.StatusOK, again.Code, "body: %s", again.Body.String())
}
