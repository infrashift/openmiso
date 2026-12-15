// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestAgent_ServiceNamespaces registers the same service ID in two
// namespaces. The agent keeps both, and syncs both to the catalog
// (ADR-0024).
func TestAgent_ServiceNamespaces(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, "")
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")

	newReq := func(method, target string, body interface{}) *http.Request {
		if body == nil {
			return httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody)
		}
		return httptest.NewRequestWithContext(t.Context(), method, target, jsonReader(body))
	}

	_, err := a.srv.NamespaceCreate(httptest.NewRecorder(), newReq(http.MethodPut, "/v1/namespace", map[string]string{"Name": "team-a"}))
	require.NoError(t, err)

	register := func(target string, port int) {
		t.Helper()
		body := map[string]interface{}{"ID": "web", "Name": "web", "Port": port}
		_, regErr := a.srv.AgentRegisterService(httptest.NewRecorder(), newReq(http.MethodPut, target, body))
		require.NoError(t, regErr)
	}
	register("/v1/agent/service/register", 80)
	register("/v1/agent/service/register?ns=team-a", 8080)

	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	inTeamA := a.State.Service(structs.NewServiceID("web", &teamA))
	require.NotNil(t, inTeamA)
	require.Equal(t, 8080, inTeamA.Port)
	inDefault := a.State.Service(structs.NewServiceID("web", nil))
	require.NotNil(t, inDefault)
	require.Equal(t, 80, inDefault.Port)

	raw, err := a.srv.AgentServices(httptest.NewRecorder(), newReq(http.MethodGet, "/v1/agent/services?ns=team-a", nil))
	require.NoError(t, err)
	listed, ok := raw.(map[string]*api.AgentService)
	require.True(t, ok)
	require.Len(t, listed, 1)
	require.Equal(t, 8080, listed["web"].Port)

	retry.Run(t, func(r *retry.R) {
		raw, readErr := a.srv.CatalogServiceNodes(httptest.NewRecorder(), newReq(http.MethodGet, "/v1/catalog/service/web?ns=team-a", nil))
		require.NoError(r, readErr)
		nodes, ok := raw.(structs.ServiceNodes)
		require.True(r, ok)
		require.Len(r, nodes, 1)
		require.Equal(r, 8080, nodes[0].ServicePort)
		require.Equal(r, "team-a", nodes[0].NamespaceOrEmpty())
	})

	_, err = a.srv.AgentDeregisterService(httptest.NewRecorder(), newReq(http.MethodPut, "/v1/agent/service/deregister/web?ns=team-a", nil))
	require.NoError(t, err)
	require.Nil(t, a.State.Service(structs.NewServiceID("web", &teamA)))
	require.NotNil(t, a.State.Service(structs.NewServiceID("web", nil)), "the deregister removes only the service of team-a")

	_, err = a.srv.AgentRegisterService(httptest.NewRecorder(), newReq(http.MethodPut, "/v1/agent/service/register?ns=*",
		map[string]interface{}{"Name": "db"}))
	require.ErrorContains(t, err, "wildcard")
}
