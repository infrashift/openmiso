// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/square/go-jose.v2/jwt"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
)

// TestACLEndpoint_Refresh_jwt checks POST /v1/acl/refresh with a jwt auth
// method (ADR-0036). A new JWT of the same identity gives the login token a new
// expiration time. The token keeps its secret.
func TestACLEndpoint_Refresh_jwt(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, TestACLConfigWithParams(t, nil))
	defer func() { require.NoError(t, a.Shutdown()) }()
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	oidcServer := oidcauthtest.Start(t)
	pubKey, privKey := oidcServer.SigningKeys()
	method, err := upsertTestCustomizedAuthMethod(a.RPC, TestDefaultInitialManagementToken, "dc1", func(m *structs.ACLAuthMethod) {
		m.Type = "jwt"
		m.MaxTokenTTL = time.Hour
		m.Config = map[string]interface{}{
			"JWTSupportedAlgs":     []string{"ES256"},
			"BoundAudiences":       []string{"https://miso.test"},
			"BoundIssuer":          "https://legit.issuer.internal/",
			"JWTValidationPubKeys": []string{pubKey},
			"ClaimMappings":        map[string]string{"service": "service"},
		}
	})
	require.NoError(t, err)
	_, err = upsertTestCustomizedBindingRule(a.RPC, TestDefaultInitialManagementToken, "dc1", func(rule *structs.ACLBindingRule) {
		rule.AuthMethod = method.Name
		rule.BindType = structs.BindingRuleBindTypeService
		rule.BindName = "${value.service}"
	})
	require.NoError(t, err)

	signed := func(service string) string {
		claims := jwt.Claims{
			Subject:   "web-task",
			Audience:  jwt.Audience{"https://miso.test"},
			Issuer:    "https://legit.issuer.internal/",
			NotBefore: jwt.NewNumericDate(time.Now().Add(-5 * time.Second)),
			Expiry:    jwt.NewNumericDate(time.Now().Add(5 * time.Second)),
		}
		private := struct {
			Service string `json:"service"`
		}{Service: service}
		data, signErr := oidcauthtest.SignJWT(privKey, claims, private)
		require.NoError(t, signErr)
		return data
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/acl/login", jsonBody(&structs.ACLLoginParams{AuthMethod: method.Name, BearerToken: signed("web")}))
	require.NoError(t, err)
	obj, err := a.srv.ACLLogin(httptest.NewRecorder(), req)
	require.NoError(t, err)
	login, ok := obj.(*structs.ACLToken)
	require.True(t, ok)
	require.NotNil(t, login.ExpirationTime)

	refresh := func(secret, service string) (*structs.ACLToken, error) {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/acl/refresh", jsonBody(&structs.ACLLoginParams{AuthMethod: method.Name, BearerToken: signed(service)}))
		require.NoError(t, reqErr)
		if secret != "" {
			req.Header.Add("X-Miso-Token", secret)
		}
		out, refreshErr := a.srv.ACLRefresh(httptest.NewRecorder(), req)
		if refreshErr != nil {
			return nil, refreshErr
		}
		token, isToken := out.(*structs.ACLToken)
		require.True(t, isToken)
		return token, nil
	}

	t.Run("same identity", func(t *testing.T) {
		time.Sleep(20 * time.Millisecond)
		out, err := refresh(login.SecretID, "web")
		require.NoError(t, err)
		require.Equal(t, login.SecretID, out.SecretID)
		require.True(t, out.ExpirationTime.After(*login.ExpirationTime))
		require.InDelta(t, float64(time.Hour), float64(out.ExpirationTTL), float64(time.Second))
	})

	t.Run("other service", func(t *testing.T) {
		_, err := refresh(login.SecretID, "db")
		testutil.RequireErrorContains(t, err, "other grants")
	})

	t.Run("no token", func(t *testing.T) {
		_, err := refresh("", "web")
		require.Equal(t, HTTPError{StatusCode: http.StatusUnauthorized, Reason: "Supplied token does not exist"}, err)
	})
}
