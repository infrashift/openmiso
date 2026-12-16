// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/testrpc"
)

// TestHTTP_NullBody sends JSON null as a body and as an item of a list. The
// decoder makes a nil pointer of it. A handler must not use the pointer,
// because a panic in an RPC handler stops the server.
func TestHTTP_NullBody(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken("root"))

	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/v1/query", `null`},
		{"PUT", "/v1/query/8f246b77-f3e1-ff88-5b48-8ec93abf3e05", `null`},
		{"PUT", "/v1/connect/ca/configuration", `null`},
		{"POST", "/v1/connect/intentions", `null`},
		{"PUT", "/v1/connect/intentions/8f246b77-f3e1-ff88-5b48-8ec93abf3e05", `null`},
		{"PUT", "/v1/connect/intentions/exact?source=web&destination=db", `null`},
		{"POST", "/v1/agent/connect/authorize", `null`},
		{"PUT", "/v1/agent/service/register", `null`},
		{"PUT", "/v1/agent/service/register", `{"Name": "web", "Checks": [null]}`},
		{"PUT", "/v1/agent/service/register", `{"Name": "web", "Connect": {"SidecarService": {"Checks": [null]}}}`},
		{"PUT", "/v1/agent/check/register", `null`},
		{"PUT", "/v1/agent/check/update/none", `null`},
		{"PUT", "/v1/agent/token/default", `null`},
		{"PUT", "/v1/catalog/register", `null`},
		{"PUT", "/v1/catalog/register", `{"Node": "n", "Address": "10.0.0.1", "Checks": [null]}`},
		{"PUT", "/v1/catalog/deregister", `null`},
		{"PUT", "/v1/config", `null`},
		{"PUT", "/v1/config", `{"Kind": "service-intentions", "Name": "db", "Sources": [null]}`},
		{"PUT", "/v1/config", `{"Kind": "service-intentions", "Name": "db", "Sources": [{"Name": "web", "Permissions": [null]}]}`},
		{"PUT", "/v1/config", `{"Kind": "service-defaults", "Name": "db", "UpstreamConfig": {"Overrides": [null]}}`},
		{"PUT", "/v1/coordinate/update", `null`},
		{"POST", "/v1/discovery-chain/web", `null`},
		{"POST", "/v1/internal/acl/authorize", `null`},
		{"PUT", "/v1/internal/service-virtual-ip", `null`},
		{"PUT", "/v1/namespace", `null`},
		{"PUT", "/v1/namespace/a", `null`},
		{"PUT", "/v1/partition", `null`},
		{"PUT", "/v1/partition/a", `null`},
		{"POST", "/v1/operator/keyring", `null`},
		{"PUT", "/v1/operator/autopilot/configuration", `null`},
		{"POST", "/v1/peering/token", `null`},
		{"POST", "/v1/peering/establish", `null`},
		{"PUT", "/v1/session/create", `null`},
		{"PUT", "/v1/session/create", `{"NodeChecks": null}`},
		{"PUT", "/v1/txn", `null`},
		{"PUT", "/v1/txn", `[null]`},
		{"PUT", "/v1/txn", `[{}]`},
		{"PUT", "/v1/txn", `[{"KV": null}]`},
		{"PUT", "/v1/acl/policy", `null`},
		{"PUT", "/v1/acl/role", `{"Name": "r", "ServiceIdentities": [null]}`},
		{"PUT", "/v1/acl/role", `{"Name": "r", "NodeIdentities": [null]}`},
		{"PUT", "/v1/acl/token", `{"ServiceIdentities": [null]}`},
		{"PUT", "/v1/acl/token", `{"NodeIdentities": [null]}`},
		{"PUT", "/v1/acl/binding-rule", `null`},
		{"PUT", "/v1/acl/auth-method", `{"Name": "m", "Type": "testing", "NamespaceRules": [null]}`},
		{"POST", "/v1/acl/login", `null`},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.body, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("X-Miso-Token", "root")
			resp := httptest.NewRecorder()
			require.NotPanics(t, func() { a.srv.h.ServeHTTP(resp, req) })
			require.NotEqual(t, http.StatusNotFound, resp.Code, "the route must exist")
			require.NotContains(t, resp.Body.String(), "panic")
			require.NotEqual(t, http.StatusForbidden, resp.Code, "the token must give access")
			if strings.Contains(tc.body, "[null]") {
				require.GreaterOrEqual(t, resp.Code, http.StatusBadRequest, resp.Body.String())
				require.Contains(t, resp.Body.String(), errNullValue.Error())
			}
		})
	}
}
