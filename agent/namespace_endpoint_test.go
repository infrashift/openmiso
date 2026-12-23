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

// TestNamespaceHTTP_AllFields writes and reads each field of a namespace
// through the HTTP API (ADR-0024 end conditions).
// TestHTTP_NamespaceNotFound checks that a request in a namespace that does not
// exist is a client error and not a server error (ADR-0024).
func TestHTTP_NamespaceNotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, TestACLConfig(t))
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	serve := func(method, path string, body interface{}) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, namespaceRequest(t, method, path, body))
		return resp
	}

	for _, tc := range [...]struct {
		method, path string
		body         interface{}
	}{
		{method: http.MethodGet, path: "/v1/acl/role/name/r?ns=missing"},
		{method: http.MethodGet, path: "/v1/acl/policies?ns=missing"},
		{method: http.MethodGet, path: "/v1/kv/k?ns=missing"},
		{method: http.MethodPut, path: "/v1/kv/k?ns=missing", body: "value"},
		{method: http.MethodGet, path: "/v1/health/service/web?ns=missing"},
		{method: http.MethodPut, path: "/v1/agent/service/register?ns=missing", body: map[string]interface{}{"Name": "web"}},
	} {
		resp := serve(tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusBadRequest, resp.Code, "%s %s: %s", tc.method, tc.path, resp.Body.String())
		require.Contains(t, resp.Body.String(), `namespace not found: "missing"`)
	}

	// A read of the namespace itself, and of a role that does not exist in a namespace that
	// exists, stay 404.
	for _, path := range [...]string{"/v1/namespace/missing", "/v1/acl/role/name/r"} {
		require.Equal(t, http.StatusNotFound, serve(http.MethodGet, path, nil).Code, path)
	}
}

func TestNamespaceHTTP_AllFields(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	policyReq := structs.ACLPolicySetRequest{
		Datacenter:   "dc1",
		Policy:       structs.ACLPolicy{Name: "kv-read", Rules: `key_prefix: "": policy: "read"`},
		WriteRequest: structs.WriteRequest{Token: "root"},
	}
	var policy structs.ACLPolicy
	require.NoError(t, a.RPC(t.Context(), "ACL.PolicySet", &policyReq, &policy))
	roleReq := structs.ACLRoleSetRequest{
		Datacenter:   "dc1",
		Role:         structs.ACLRole{Name: "reader", Policies: []structs.ACLRolePolicyLink{{ID: policy.ID}}},
		WriteRequest: structs.WriteRequest{Token: "root"},
	}
	var role structs.ACLRole
	require.NoError(t, a.RPC(t.Context(), "ACL.RoleSet", &roleReq, &role))

	body := map[string]interface{}{
		"Name":        "team-a",
		"Description": "team a",
		"ACLs": map[string]interface{}{
			"PolicyDefaults": []map[string]string{{"Name": "kv-read"}},
			"RoleDefaults":   []map[string]string{{"ID": role.ID}},
		},
		"Meta": map[string]string{"owner": "platform"},
	}
	_, err := a.srv.NamespaceCreate(httptest.NewRecorder(), namespaceRequest(t, http.MethodPut, "/v1/namespace", body))
	require.NoError(t, err)

	raw, err := a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodGet, "/v1/namespace/team-a", nil))
	require.NoError(t, err)
	got, ok := raw.(*structs.Namespace)
	require.True(t, ok)
	require.Equal(t, "team a", got.Description)
	require.Equal(t, []structs.ACLLink{{ID: policy.ID, Name: "kv-read"}}, got.ACLs.PolicyDefaults)
	require.Equal(t, []structs.ACLLink{{ID: role.ID, Name: "reader"}}, got.ACLs.RoleDefaults)
	require.Equal(t, map[string]string{"owner": "platform"}, got.Meta)
	require.Nil(t, got.DeletedAt)
	require.NotZero(t, got.CreateIndex)
	require.NotZero(t, got.ModifyIndex)

	_, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodDelete, "/v1/namespace/team-a", nil))
	require.NoError(t, err)
	raw, err = a.srv.NamespaceCRUD(httptest.NewRecorder(), namespaceRequest(t, http.MethodGet, "/v1/namespace/team-a", nil))
	if err == nil {
		deleted, isNS := raw.(*structs.Namespace)
		require.True(t, isNS)
		require.NotNil(t, deleted.DeletedAt, "a read before the leader deletes the namespace shows DeletedAt")
	}
}
