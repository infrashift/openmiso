// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
)

const oidcRedirectURI = "http://127.0.0.1:8550/oidc/callback"

// oidcLoginTest has a server with an auth method of the type oidc. A binding
// rule gives a role to the members of the group miso-operators.
type oidcLoginTest struct {
	acl    *ACL
	codec  rpc.ClientCodec
	method *structs.ACLAuthMethod
	role   *structs.ACLRole
}

func newOIDCLoginTest(t *testing.T, modify func(method *structs.ACLAuthMethod)) *oidcLoginTest {
	t.Helper()
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	_, srv, codec := testACLServerWithConfig(t, nil, false)
	waitForLeaderEstablishment(t, srv)
	method, err := upsertTestCustomizedAuthMethod(codec, TestDefaultInitialManagementToken, "dc1", func(method *structs.ACLAuthMethod) {
		method.Type = "oidc"
		method.MaxTokenTTL = 5 * time.Minute
		method.Config = map[string]interface{}{
			"AllowedRedirectURIs": []string{oidcRedirectURI},
			"ClaimMappings":       map[string]string{"sub": "subject"},
			"ListClaimMappings":   map[string]string{"groups": "groups"},
		}
		modify(method)
	})
	require.NoError(t, err)
	role, err := upsertTestRole(codec, TestDefaultInitialManagementToken, "dc1")
	require.NoError(t, err)
	_, err = upsertTestBindingRule(codec, TestDefaultInitialManagementToken, "dc1", method.Name,
		`"miso-operators" in list.groups`, structs.BindingRuleBindTypeRole, role.Name)
	require.NoError(t, err)
	return &oidcLoginTest{acl: &ACL{srv: srv, logger: srv.logger}, codec: codec, method: method, role: role}
}

func (o *oidcLoginTest) authURL(nonce string, meta map[string]string) (string, error) {
	req := structs.ACLOIDCAuthURLRequest{Datacenter: "dc1", Params: &structs.ACLOIDCAuthURLParams{
		AuthMethod: o.method.Name, RedirectURI: oidcRedirectURI, ClientNonce: nonce, Meta: meta,
	}}
	var out structs.ACLOIDCAuthURLResponse
	err := o.acl.OIDCAuthURL(&req, &out)
	return out.AuthURL, err
}

func (o *oidcLoginTest) callback(state, code, nonce string) (*structs.ACLToken, error) {
	req := structs.ACLOIDCCallbackRequest{Datacenter: "dc1", Params: &structs.ACLOIDCCallbackParams{
		AuthMethod: o.method.Name, State: state, Code: code, ClientNonce: nonce,
	}}
	var out structs.ACLToken
	err := o.acl.OIDCCallback(&req, &out)
	return &out, err
}

func startOIDCProvider(t *testing.T) (provider *oidcauthtest.Server, config func(method *structs.ACLAuthMethod)) {
	t.Helper()
	provider = oidcauthtest.Start(t)
	provider.SetClientCreds("miso", "client-password")
	provider.SetAllowedRedirectURIs([]string{oidcRedirectURI})
	provider.SetExpectedAuthCode("code-1")
	return provider, func(method *structs.ACLAuthMethod) {
		method.Config["OIDCDiscoveryURL"] = provider.Addr()
		method.Config["OIDCDiscoveryCACert"] = provider.CACert()
		method.Config["OIDCClientID"] = "miso"
		method.Config["OIDCClientSecret"] = "client-password"
		method.Config["JWTSupportedAlgs"] = []string{"ES256"}
	}
}

func TestACLEndpoint_OIDC(t *testing.T) {
	t.Parallel()
	provider, config := startOIDCProvider(t)
	o := newOIDCLoginTest(t, config)

	// start starts a login and sets the claims of the user at the provider.
	start := func(t *testing.T, nonce string, groups ...string) (state string) {
		t.Helper()
		raw, err := o.authURL(nonce, map[string]string{"host": "laptop"})
		require.NoError(t, err)
		u, err := url.Parse(raw)
		require.NoError(t, err)
		require.Equal(t, "S256", u.Query().Get("code_challenge_method"))
		require.NotContains(t, raw, "client-password")
		if nonce != "" {
			require.NotContains(t, raw, nonce)
		}
		provider.SetCustomClaims(map[string]interface{}{"nonce": u.Query().Get("nonce"), "groups": groups})
		return u.Query().Get("state")
	}

	t.Run("a member of the group gets the role", func(t *testing.T) {
		state := start(t, "nonce-1", "miso-operators", "other")
		token, err := o.callback(state, "code-1", "nonce-1")
		require.NoError(t, err)
		require.Equal(t, o.method.Name, token.AuthMethod)
		require.Equal(t, `token created via OIDC login: {"host":"laptop"}`, token.Description)
		require.Len(t, token.Roles, 1)
		require.Equal(t, o.role.Name, token.Roles[0].Name)
		require.True(t, token.Local)
		require.NotNil(t, token.ExpirationTime)
		require.Equal(t, 5*time.Minute, token.ExpirationTime.Sub(token.CreateTime))

		_, err = o.callback(state, "code-1", "nonce-1")
		require.ErrorContains(t, err, "Permission denied: the OIDC login failed")
	})
	t.Run("a login without a client nonce", func(t *testing.T) {
		_, err := o.callback(start(t, "", "miso-operators"), "code-1", "")
		require.NoError(t, err)
	})
	t.Run("a user outside the group gets no token", func(t *testing.T) {
		_, err := o.callback(start(t, "nonce-1", "other"), "code-1", "nonce-1")
		require.ErrorContains(t, err, "Permission denied")
	})
	t.Run("another client nonce", func(t *testing.T) {
		for _, nonce := range []string{"", "nonce-2"} {
			_, err := o.callback(start(t, "nonce-1", "miso-operators"), "code-1", nonce)
			require.ErrorContains(t, err, "Permission denied: the client nonce")
		}
		_, err := o.callback(start(t, "", "miso-operators"), "code-1", "nonce-2")
		require.ErrorContains(t, err, "Permission denied: the client nonce")
	})
	t.Run("a code that is not correct", func(t *testing.T) {
		_, err := o.callback(start(t, "nonce-1", "miso-operators"), "code-2", "nonce-1")
		require.ErrorContains(t, err, "Permission denied: the OIDC login failed")
		require.NotContains(t, err.Error(), "unexpected auth code", "the error has text of the provider")
	})
	t.Run("large values", func(t *testing.T) {
		_, err := o.authURL(strings.Repeat("n", maxOIDCNonceBytes+1), nil)
		require.ErrorContains(t, err, "too large")
		_, err = o.authURL("n", map[string]string{"k": strings.Repeat("v", maxOIDCMetaBytes)})
		require.ErrorContains(t, err, "too large")
	})
	t.Run("another redirect URI", func(t *testing.T) {
		req := structs.ACLOIDCAuthURLRequest{Datacenter: "dc1", Params: &structs.ACLOIDCAuthURLParams{
			AuthMethod: o.method.Name, RedirectURI: "https://evil.example.com/oidc/callback",
		}}
		err := o.acl.OIDCAuthURL(&req, &structs.ACLOIDCAuthURLResponse{})
		require.ErrorContains(t, err, "Permission denied: unauthorized redirect_uri")
	})
	t.Run("a request with a token or without parameters", func(t *testing.T) {
		req := structs.ACLOIDCAuthURLRequest{Datacenter: "dc1", Params: &structs.ACLOIDCAuthURLParams{AuthMethod: o.method.Name}}
		req.Token = "a-token"
		require.ErrorContains(t, o.acl.OIDCAuthURL(&req, &structs.ACLOIDCAuthURLResponse{}), "do not provide a token")
		require.ErrorContains(t, o.acl.OIDCAuthURL(&structs.ACLOIDCAuthURLRequest{}, &structs.ACLOIDCAuthURLResponse{}), "Missing auth")
		require.ErrorContains(t, o.acl.OIDCCallback(&structs.ACLOIDCCallbackRequest{}, &structs.ACLToken{}), "Missing auth")
	})
	t.Run("the login with a bearer token", func(t *testing.T) {
		req := structs.ACLLoginRequest{Datacenter: "dc1", Auth: &structs.ACLLoginParams{AuthMethod: o.method.Name, BearerToken: "x"}}
		require.ErrorContains(t, o.acl.Login(&req, &structs.ACLToken{}), `incompatible with type "oidc"`)
	})
}

// TestACLEndpoint_OIDC_Methods checks the settings of the auth method, and that
// the type jwt has no login in a browser.
func TestACLEndpoint_OIDC_Methods(t *testing.T) {
	t.Parallel()
	_, config := startOIDCProvider(t)
	o := newOIDCLoginTest(t, func(method *structs.ACLAuthMethod) {
		config(method)
		for _, key := range []string{"OIDCClientID", "OIDCClientSecret", "AllowedRedirectURIs"} {
			delete(method.Config, key)
		}
		method.Type = "jwt"
	})
	_, err := o.authURL("", nil)
	require.ErrorContains(t, err, "Permission denied: auth method")
	_, err = o.callback("s", "c", "")
	require.ErrorContains(t, err, "Permission denied: auth method")

	set := func(modify func(method *structs.ACLAuthMethod)) error {
		_, err := upsertTestCustomizedAuthMethod(o.codec, TestDefaultInitialManagementToken, "dc1", func(method *structs.ACLAuthMethod) {
			method.Type = "oidc"
			method.MaxTokenTTL = 5 * time.Minute
			method.Config = map[string]interface{}{"AllowedRedirectURIs": []string{oidcRedirectURI}}
			config(method)
			modify(method)
		})
		return err
	}
	require.NoError(t, set(func(method *structs.ACLAuthMethod) { method.Config["OIDCClientUsePKCE"] = false }))
	require.ErrorContains(t, set(func(method *structs.ACLAuthMethod) { method.MaxTokenTTL = 0 }), "MaxTokenTTL is required")
	require.ErrorContains(t, set(func(method *structs.ACLAuthMethod) { delete(method.Config, "OIDCClientSecret") }), "OIDCClientSecret")
	require.ErrorContains(t, set(func(method *structs.ACLAuthMethod) { method.Config["OIDCClientName"] = "x" }), "OIDCClientName")
}

// TestACLEndpoint_OIDC_Hydra does a login with a real Ory Hydra. See
// TestACLEndpoint_Login_jwt_Hydra for the environment.
func TestACLEndpoint_OIDC_Hydra(t *testing.T) {
	hydra := oidcauthtest.HydraFromEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client := hydra.NewClient(ctx, t)
	o := newOIDCLoginTest(t, func(method *structs.ACLAuthMethod) {
		method.Config["OIDCDiscoveryURL"] = hydra.Issuer
		method.Config["OIDCClientID"] = client.ID
		method.Config["OIDCClientSecret"] = client.Secret
		method.Config["OIDCScopes"] = []string{"profile"}
	})
	login := func(groups ...string) (*structs.ACLToken, error) {
		authURL, err := o.authURL("nonce-1", nil) //nolint:contextcheck // an RPC handler has no context.
		require.NoError(t, err)
		code, state := hydra.RunFlow(ctx, t, authURL, client.RedirectURI, "operator-1", map[string]any{"groups": groups})
		return o.callback(state, code, "nonce-1") //nolint:contextcheck // an RPC handler has no context.
	}
	token, err := login("miso-operators")
	require.NoError(t, err)
	require.Len(t, token.Roles, 1)
	require.Equal(t, o.role.Name, token.Roles[0].Name)
	_, err = login("other")
	require.ErrorContains(t, err, "Permission denied")
}
