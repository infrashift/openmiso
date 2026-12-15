// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/testrpc"
)

func namespaceRequest(t *testing.T, method, path string, body interface{}) *http.Request {
	t.Helper()
	var req *http.Request
	if body == nil {
		req = httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody)
	} else {
		req = httptest.NewRequestWithContext(t.Context(), method, path, jsonBody(body))
	}
	req.Header.Add("X-Miso-Token", "root")
	return req
}

func TestNamespaceHTTP(t *testing.T) {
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
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	raw, err := a.srv.NamespaceCreate(httptest.NewRecorder(), namespaceRequest(t, http.MethodPut, "/v1/namespace",
		map[string]interface{}{"Name": "Team-A", "Description": "team a"}))
	require.NoError(t, err)
	created, ok := raw.(*structs.Namespace)
	require.True(t, ok)
	require.Equal(t, "team-a", created.Name)

	raw, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodPut, "/v1/namespace/team-a",
		map[string]interface{}{"Description": "changed"}))
	require.NoError(t, err)
	changed, ok := raw.(*structs.Namespace)
	require.True(t, ok)
	require.Equal(t, "changed", changed.Description)

	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodPut, "/v1/namespace/team-a",
		map[string]interface{}{"Name": "other"}))
	require.ErrorContains(t, err, "do not match")

	raw, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodGet, "/v1/namespace/team-a", nil))
	require.NoError(t, err)
	read, ok := raw.(*structs.Namespace)
	require.True(t, ok)
	require.Equal(t, "changed", read.Description)

	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodGet, "/v1/namespace/missing", nil))
	var httpErr HTTPError
	require.ErrorAs(t, err, &httpErr)
	require.Equal(t, http.StatusNotFound, httpErr.StatusCode)

	raw, err = a.srv.NamespaceList(httptest.NewRecorder(), namespaceRequest(t, http.MethodGet, "/v1/namespaces", nil))
	require.NoError(t, err)
	list, ok := raw.([]*structs.Namespace)
	require.True(t, ok)
	require.Len(t, list, 2)

	raw, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodDelete, "/v1/namespace/team-a", nil))
	require.NoError(t, err)
	require.Equal(t, true, raw)

	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodDelete, "/v1/namespace/default", nil))
	require.ErrorContains(t, err, "cannot delete")

	anonymous := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/namespace/default", http.NoBody)
	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), anonymous)
	require.NoError(t, err, "a token can read its own namespace")
	anonymous = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/namespace/team-a", http.NoBody)
	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), anonymous)
	require.ErrorContains(t, err, "Permission denied")
}
