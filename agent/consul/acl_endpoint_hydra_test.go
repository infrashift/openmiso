// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
)

// TestACLEndpoint_Login_jwt_Hydra logs in with an ID token of a real Ory
// Hydra. The jwt auth method reads the keys from the discovery document of
// Hydra. A binding rule gives a role to the members of one group. The test
// runs only when the environment has MISO_TEST_OIDC_ISSUER and
// MISO_TEST_OIDC_ADMIN_URL (scripts/oidc-test-idp.sh).
func TestACLEndpoint_Login_jwt_Hydra(t *testing.T) {
	hydra := oidcauthtest.HydraFromEnv(t)
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	waitForLeaderEstablishment(t, srv)
	aclEp := ACL{srv: srv}

	client := hydra.NewClient(ctx, t)

	method, err := upsertTestCustomizedAuthMethod(codec, TestDefaultInitialManagementToken, "dc1", func(method *structs.ACLAuthMethod) {
		method.Type = "jwt"
		method.Config = map[string]interface{}{
			"OIDCDiscoveryURL":  hydra.Issuer,
			"BoundIssuer":       hydra.Issuer,
			"BoundAudiences":    []string{client.ID},
			"ClaimMappings":     map[string]string{"sub": "subject"},
			"ListClaimMappings": map[string]string{"groups": "groups"},
		}
	})
	require.NoError(t, err)

	role, err := upsertTestRole(codec, TestDefaultInitialManagementToken, "dc1")
	require.NoError(t, err)

	_, err = upsertTestBindingRule(
		codec, TestDefaultInitialManagementToken, "dc1", method.Name,
		`"miso-operators" in list.groups`,
		structs.BindingRuleBindTypeRole,
		role.Name,
	)
	require.NoError(t, err)

	login := func(token string) (*structs.ACLToken, error) {
		req := structs.ACLLoginRequest{
			Auth: &structs.ACLLoginParams{
				AuthMethod:  method.Name,
				BearerToken: token,
			},
			Datacenter: "dc1",
		}
		var resp structs.ACLToken
		err := aclEp.Login(&req, &resp)
		return &resp, err
	}

	t.Run("a member of the group gets the role", func(t *testing.T) {
		idToken := hydra.IDToken(ctx, t, client, "operator-1",
			map[string]any{"groups": []string{"miso-operators", "other"}})
		tok, err := login(idToken)
		require.NoError(t, err)
		require.Equal(t, method.Name, tok.AuthMethod)
		require.Len(t, tok.Roles, 1)
		require.Equal(t, role.Name, tok.Roles[0].Name)
	})

	t.Run("a user outside the group gets no token", func(t *testing.T) {
		idToken := hydra.IDToken(ctx, t, client, "visitor-1",
			map[string]any{"groups": []string{"other"}})
		_, err := login(idToken)
		require.ErrorContains(t, err, "Permission denied")
	})

	t.Run("a token for another client is rejected", func(t *testing.T) {
		other := hydra.NewClient(ctx, t)
		idToken := hydra.IDToken(ctx, t, other, "operator-2",
			map[string]any{"groups": []string{"miso-operators"}})
		_, err := login(idToken)
		require.Error(t, err)
	})
}
