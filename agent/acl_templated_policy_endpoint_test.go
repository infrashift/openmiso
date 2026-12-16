// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/testrpc"
)

// templatedPolicyAgent starts an agent with ACLs and returns a client with the
// initial management token.
func templatedPolicyAgent(t *testing.T) (*TestAgent, *api.Client) {
	t.Helper()
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	a := NewTestAgent(t, TestACLConfigWithParams(t, nil))
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken(TestDefaultInitialManagementToken))
	return a, clientWithSecret(t, a, TestDefaultInitialManagementToken)
}

// clientWithSecret returns a client of the agent that uses the secret.
func clientWithSecret(t *testing.T, a *TestAgent, secret string) *api.Client {
	t.Helper()
	client, err := api.NewClient(&api.Config{Address: a.HTTPAddr(), Token: secret})
	require.NoError(t, err)
	return client
}

// apiTemplate returns a templated policy of the API.
func apiTemplate(template, name string) *api.ACLTemplatedPolicy {
	p := &api.ACLTemplatedPolicy{TemplateName: template}
	if name != "" {
		p.TemplateVariables = &api.ACLTemplatedPolicyVariables{Name: name}
	}
	return p
}

// TestACLTemplatedPolicy_HTTP checks the endpoints through the Go client.
func TestACLTemplatedPolicy_HTTP(t *testing.T) {
	t.Parallel()
	a, client := templatedPolicyAgent(t)

	templates, _, err := client.ACL().TemplatedPolicyList(nil)
	require.NoError(t, err)
	require.Len(t, templates, len(structs.ACLTemplates()))
	require.Contains(t, templates[structs.ACLTemplateService].Template, "{{.Name}}-sidecar-proxy")

	template, _, err := client.ACL().TemplatedPolicyReadByName(structs.ACLTemplateNode, nil)
	require.NoError(t, err)
	require.Equal(t, templates[structs.ACLTemplateNode], *template)
	template, _, err = client.ACL().TemplatedPolicyReadByName("builtin/other", nil)
	require.NoError(t, err)
	require.Nil(t, template)

	policy, _, err := client.ACL().TemplatedPolicyPreview(apiTemplate(structs.ACLTemplateService, "web"), nil)
	require.NoError(t, err)
	require.Contains(t, policy.Rules, `service: "web": policy: "write"`)
	_, _, err = client.ACL().TemplatedPolicyPreview(apiTemplate(structs.ACLTemplateDNS, ""), nil)
	require.NoError(t, err)
	_, _, err = client.Namespaces().Create(&api.Namespace{Name: "ns1"}, nil)
	require.NoError(t, err)
	_, _, err = client.ACL().TemplatedPolicyPreview(apiTemplate(structs.ACLTemplateDNS, ""), &api.WriteOptions{Namespace: "ns1"})
	require.ErrorContains(t, err, "400")
	require.ErrorContains(t, err, "a namespace other than default cannot have this rule")

	for _, tc := range []struct {
		method, path, body, secret string
		status                     int
	}{
		{http.MethodGet, "/v1/acl/templated-policies", "", "", http.StatusForbidden},
		{http.MethodGet, "/v1/acl/templated-policy/name/builtin/dns", "", "", http.StatusForbidden},
		{http.MethodPost, "/v1/acl/templated-policy/preview/builtin/dns", "", "", http.StatusForbidden},
		{http.MethodPost, "/v1/acl/templated-policy/preview/builtin/dns", "", TestDefaultInitialManagementToken, http.StatusOK},
		{http.MethodPost, "/v1/acl/templated-policy/preview/builtin/service", "", TestDefaultInitialManagementToken, http.StatusBadRequest},
		{http.MethodPost, "/v1/acl/templated-policy/preview/builtin/service", "{", TestDefaultInitialManagementToken, http.StatusBadRequest},
		{http.MethodPost, "/v1/acl/templated-policy/preview/builtin/other", "{}", TestDefaultInitialManagementToken, http.StatusNotFound},
		{http.MethodGet, "/v1/acl/templated-policy/name/", "", TestDefaultInitialManagementToken, http.StatusBadRequest},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("X-Miso-Token", tc.secret)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(t, tc.status, resp.Code, "%s %s: %s", tc.method, tc.path, resp.Body.String())
	}
}

// TestACLTemplatedPolicy_Access checks that a token and a role give the access of
// their templates, and no more.
func TestACLTemplatedPolicy_Access(t *testing.T) {
	t.Parallel()
	a, client := templatedPolicyAgent(t)

	role, _, err := client.ACL().RoleCreate(&api.ACLRole{
		Name: "nodes", TemplatedPolicies: []*api.ACLTemplatedPolicy{apiTemplate(structs.ACLTemplateNode, "n1")},
	}, nil)
	require.NoError(t, err)
	token, _, err := client.ACL().TokenCreate(&api.ACLToken{
		Roles:             []*api.ACLTokenRoleLink{{ID: role.ID}},
		TemplatedPolicies: []*api.ACLTemplatedPolicy{apiTemplate(structs.ACLTemplateService, "web")},
	}, nil)
	require.NoError(t, err)

	requests := []structs.ACLAuthorizationRequest{
		{Resource: "service", Segment: "web", Access: "write"},
		{Resource: "service", Segment: "api", Access: "write"},
		{Resource: "node", Segment: "n1", Access: "write"},
		{Resource: "node", Segment: "n2", Access: "write"},
		{Resource: "acl", Access: "read"},
	}
	body, err := json.Marshal(requests)
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/internal/acl/authorize", strings.NewReader(string(body)))
	req.Header.Set("X-Miso-Token", token.SecretID)
	resp := httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var answers []structs.ACLAuthorizationResponse
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &answers))
	allowed := make([]bool, 0, len(answers))
	for _, answer := range answers {
		allowed = append(allowed, answer.Allow)
	}
	require.Equal(t, []bool{true, false, true, false, false}, allowed)

	expanded, _, err := client.ACL().TokenReadExpanded(token.AccessorID, nil)
	require.NoError(t, err)
	require.Len(t, expanded.ExpandedPolicies, 2)
	clone, _, err := client.ACL().TokenClone(token.AccessorID, "clone", nil)
	require.NoError(t, err)
	require.Equal(t, token.TemplatedPolicies, clone.TemplatedPolicies)
	entries, _, err := client.ACL().TokenList(nil)
	require.NoError(t, err)
	count := 0
	for _, entry := range entries {
		count += len(entry.TemplatedPolicies)
	}
	require.Equal(t, 2, count)

	_, _, err = client.ACL().RoleCreate(&api.ACLRole{
		Name: "bad", TemplatedPolicies: []*api.ACLTemplatedPolicy{apiTemplate("builtin/other", "")},
	}, nil)
	require.ErrorContains(t, err, "unknown templated policy")
}

// TestACLTemplatedPolicy_BindingRule checks the write of a binding rule.
func TestACLTemplatedPolicy_BindingRule(t *testing.T) {
	t.Parallel()
	a, client := templatedPolicyAgent(t)
	method, err := upsertTestCustomizedAuthMethod(a.RPC, TestDefaultInitialManagementToken, "dc1", func(*structs.ACLAuthMethod) {})
	require.NoError(t, err)

	create := func(bindType api.BindingRuleBindType, bindName, value string) (*api.ACLBindingRule, error) {
		rule := &api.ACLBindingRule{AuthMethod: method.Name, BindType: bindType, BindName: bindName}
		if value != "" {
			rule.BindVars = &api.ACLTemplatedPolicyVariables{Name: value}
		}
		created, _, createErr := client.ACL().BindingRuleCreate(rule, nil)
		return created, createErr
	}
	created, err := create(api.BindingRuleBindTypeTemplatedPolicy, structs.ACLTemplateService, "${serviceaccount.name}")
	require.NoError(t, err)
	read, _, err := client.ACL().BindingRuleRead(created.ID, nil)
	require.NoError(t, err)
	require.Equal(t, "${serviceaccount.name}", read.BindVars.Name)

	_, err = create(api.BindingRuleBindTypeTemplatedPolicy, structs.ACLTemplateService, "${unknown}")
	require.ErrorContains(t, err, "Invalid Binding Rule")
	_, err = create(api.BindingRuleBindTypeTemplatedPolicy, "${serviceaccount.name}", "")
	require.ErrorContains(t, err, "unknown templated policy")
	_, err = create(api.BindingRuleBindTypeService, "web", "web")
	require.ErrorContains(t, err, "BindVars is only for")
}
