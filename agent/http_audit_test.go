// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/audit"
	"github.com/infrashift/openmiso/testrpc"
)

// startAuditAgent starts an agent with an audit log at path.
func startAuditAgent(t *testing.T, path, sinkOptions string) *TestAgent {
	t.Helper()
	a := NewTestAgent(t, TestACLConfigWithParams(t, nil)+fmt.Sprintf("\naudit: {enabled: true, sink: file: {path: %q%s}}\n", path, sinkOptions))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken(TestDefaultInitialManagementToken))
	return a
}

// auditEventsOf gives the events of the requests with the user agent name,
// and the text of the log.
func auditEventsOf(t *testing.T, path, name string) (found []audit.Payload, text string) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test sets the path.
	require.NoError(t, err)
	for line := range strings.Lines(string(raw)) {
		var e audit.Event
		require.NoError(t, json.Unmarshal([]byte(line), &e), line)
		if e.Payload.Request.UserAgent == name {
			found = append(found, e.Payload)
		}
	}
	return found, string(raw)
}

func TestHTTP_AuditLog(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.json")
	a := startAuditAgent(t, path, `, rotate_duration: "24h"`)
	const unknown = "0b1c8f3e-1111-2222-3333-444455556666"

	for name, tc := range map[string]struct {
		method, target, secret, body string
		status, accessor, endpoint   string
	}{
		"management": {"PUT", "/v1/kv/app/one?ns=default&partition=default", TestDefaultInitialManagementToken, "private-body", "200", "", "/v1/kv/app/one"},
		"query":      {"GET", "/v1/agent/self?token=" + TestDefaultInitialManagementToken, "", "", "200", "", "/v1/agent/self"},
		"anonymous":  {"GET", "/v1/kv/app/one", "", "", "403", acl.AnonymousTokenID, "/v1/kv/app/one"},
		"unknown":    {"GET", "/v1/kv/app/one", unknown, "", "403", "", "/v1/kv/app/one"},
		"no path":    {"GET", "/v1/none", "", "", "404", acl.AnonymousTokenID, "/v1/none"},
		"old ACL":    {"GET", "/v1/acl/info/" + unknown, "", "", "", acl.AnonymousTokenID, "/v1/acl/info/<hidden>"},
		"no method":  {"DELETE", "/v1/agent/self", "", "", "405", acl.AnonymousTokenID, "/v1/agent/self"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.target, strings.NewReader(tc.body))
			req.Header.Set("User-Agent", name)
			if tc.secret != "" {
				req.Header.Set("X-Miso-Token", tc.secret)
			}
			a.srv.h.ServeHTTP(httptest.NewRecorder(), req)

			events, _ := auditEventsOf(t, path, name)
			require.Len(t, events, 2)
			start, complete := events[0], events[1]
			require.Equal(t, audit.OperationStart, start.Stage)
			require.Nil(t, start.Response)
			require.Equal(t, audit.OperationComplete, complete.Stage)
			require.NotNil(t, complete.Response)
			require.Equal(t, start.Request, complete.Request)
			require.Equal(t, start.Auth, complete.Auth)
			require.NotEmpty(t, start.Request.ID)
			require.NotEqual(t, start.ID, complete.ID)
			require.Equal(t, tc.method, start.Request.Operation)
			require.Equal(t, tc.endpoint, start.Request.Endpoint)
			if tc.status != "" {
				require.Equal(t, tc.status, complete.Response.Status)
			}
			switch name {
			case "management", "query":
				require.NotEmpty(t, start.Auth.AccessorID)
				require.NotEqual(t, acl.AnonymousTokenID, start.Auth.AccessorID)
				require.NotNil(t, start.Auth.CreateTime)
			case "unknown":
				require.Empty(t, start.Auth.AccessorID)
				require.Equal(t, auditTokenNotFound, start.Auth.Error)
			default:
				require.Equal(t, tc.accessor, start.Auth.AccessorID)
			}
		})
	}
	events, raw := auditEventsOf(t, path, "management")
	require.Equal(t, "default", events[0].Request.Partition)
	require.Equal(t, "default", events[0].Request.Namespace)
	for _, secret := range []string{TestDefaultInitialManagementToken, unknown, "private-body"} {
		require.NotContains(t, raw, secret)
	}
}

// TestHTTP_AuditLog_Network checks a real connection. The client gets the
// headers of a stream before the stream ends, so the recorder passes each
// flush. The shutdown does not lose the last event.
func TestHTTP_AuditLog_Network(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.json")
	a := startAuditAgent(t, path, `, rotate_bytes: 25165824`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+a.HTTPAddr()+"/v1/agent/metrics/stream", http.NoBody)
	require.NoError(t, err)
	req.Header.Set("X-Miso-Token", TestDefaultInitialManagementToken)
	req.Header.Set("User-Agent", "stream")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	events, _ := auditEventsOf(t, path, "stream")
	require.Len(t, events, 1, "the stream is open")
	require.NoError(t, resp.Body.Close())
	require.NoError(t, a.Shutdown())
	events, _ = auditEventsOf(t, path, "stream")
	require.Len(t, events, 2)
}

// TestHTTP_AuditLog_WriteFails checks that a full disk does not stop requests.
func TestHTTP_AuditLog_WriteFails(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := startAuditAgent(t, "/dev/full", "")
	resp := httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/status/leader", http.NoBody))
	require.Equal(t, http.StatusOK, resp.Code)
}

// TestWithAudit_Panic checks that a panic of a handler gives both events.
func TestWithAudit_Panic(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.json")
	a := startAuditAgent(t, path, `, rotate_bytes: 25165824`)
	h := a.srv.withAudit(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { http.Error(nil, "", 0) }))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/x", http.NoBody)
	req.Header.Set("User-Agent", "panic")
	require.Panics(t, func() { h.ServeHTTP(httptest.NewRecorder(), req) })
	events, _ := auditEventsOf(t, path, "panic")
	require.Len(t, events, 2)
	require.Equal(t, "500", events[1].Response.Status)
}
