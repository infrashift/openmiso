// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
	"github.com/infrashift/openmiso/testrpc"
)

// TestACLOIDC_HTTP checks the response codes and the fields of an OIDC login.
func TestACLOIDC_HTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, TestACLConfigWithParams(t, nil))
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1", testrpc.WithToken(TestDefaultInitialManagementToken))
	provider := oidcauthtest.Start(t)
	provider.SetClientCreds("miso", "client-password")
	provider.SetExpectedAuthCode("code-1")
	method, err := upsertTestCustomizedAuthMethod(a.RPC, TestDefaultInitialManagementToken, "dc1", func(method *structs.ACLAuthMethod) {
		method.Type = "oidc"
		method.MaxTokenTTL = 5 * time.Minute
		method.Config = map[string]interface{}{
			"OIDCDiscoveryURL": provider.Addr(), "OIDCDiscoveryCACert": provider.CACert(),
			"OIDCClientID": "miso", "OIDCClientSecret": "client-password",
			"AllowedRedirectURIs": []string{"https://example.com"}, "JWTSupportedAlgs": []string{"ES256"},
			"ClaimMappings": map[string]string{"sub": "subject"},
		}
	})
	require.NoError(t, err)
	_, err = upsertTestCustomizedBindingRule(a.RPC, TestDefaultInitialManagementToken, "dc1", func(rule *structs.ACLBindingRule) {
		rule.AuthMethod = method.Name
		rule.BindType = structs.BindingRuleBindTypeService
		rule.BindName = "operator"
	})
	require.NoError(t, err)

	post := func(path string, body map[string]interface{}) (int, string) {
		data, marshalErr := json.Marshal(body)
		require.NoError(t, marshalErr)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(string(data))))
		return resp.Code, resp.Body.String()
	}
	status, body := post("/v1/acl/oidc/auth-url", map[string]interface{}{
		"AuthMethod": method.Name, "RedirectURI": "https://example.com", "ClientNonce": "n",
	})
	require.Equal(t, http.StatusOK, status, body)
	var start struct{ AuthURL string }
	require.NoError(t, json.Unmarshal([]byte(body), &start))
	u, err := url.Parse(start.AuthURL)
	require.NoError(t, err)
	provider.SetCustomClaims(map[string]interface{}{"nonce": u.Query().Get("nonce")})
	finish := map[string]interface{}{
		"AuthMethod": method.Name, "State": u.Query().Get("state"), "Code": "code-1", "ClientNonce": "n",
	}
	status, body = post("/v1/acl/oidc/callback", finish)
	require.Equal(t, http.StatusOK, status, body)
	var token structs.ACLToken
	require.NoError(t, json.Unmarshal([]byte(body), &token))
	require.NotEmpty(t, token.SecretID)
	require.Equal(t, "token created via OIDC login", token.Description)

	for _, tc := range []struct {
		path string
		body map[string]interface{}
		want int
	}{
		{"callback", finish, http.StatusForbidden},
		{"callback", map[string]interface{}{"AuthMethod": method.Name}, http.StatusBadRequest},
		{"auth-url", map[string]interface{}{"AuthMethod": method.Name}, http.StatusBadRequest},
		{"auth-url", nil, http.StatusBadRequest},
		{"callback", nil, http.StatusBadRequest},
		{"auth-url", map[string]interface{}{"AuthMethod": method.Name, "RedirectURI": "https://evil.example.com"}, http.StatusForbidden},
	} {
		status, body := post("/v1/acl/oidc/"+tc.path, tc.body)
		require.Equal(t, tc.want, status, "%v %s", tc, body)
	}
}
