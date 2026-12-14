// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package oidcauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
	"github.com/infrashift/openmiso/logging"
)

// hydraTestSubject is the subject that the test gives to Hydra at login.
const hydraTestSubject = "miso-oidc-test-user"

// hydraTestGroup is the group claim that the test puts in the ID token.
const hydraTestGroup = "miso-operators"

// hydraTestClaims are the extra claims of the ID token.
var hydraTestClaims = map[string]any{"groups": []string{hydraTestGroup}}

// TestHydra_OIDCAuthCodeFlow runs the auth code flow of the oidc
// type against Hydra. Then it verifies the ID token of a second flow with the
// jwt type, which reads the keys from the discovery document of Hydra.
func TestHydra_OIDCAuthCodeFlow(t *testing.T) {
	env := oidcauthtest.HydraFromEnv(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	client := env.NewClient(ctx, t)

	oidcAuth, err := New(&Config{
		Type:                TypeOIDC,
		OIDCDiscoveryURL:    env.Issuer,
		OIDCClientID:        client.ID,
		OIDCClientSecret:    client.Secret,
		OIDCScopes:          []string{"profile"},
		AllowedRedirectURIs: []string{client.RedirectURI},
		ClaimMappings:       map[string]string{"sub": "subject"},
		ListClaimMappings:   map[string]string{"groups": "groups"},
	}, logging.NewDiscard())
	require.NoError(t, err)
	defer oidcAuth.Stop()

	t.Run("oidc type", func(t *testing.T) {
		authURL, err := oidcAuth.GetAuthCodeURL(ctx, client.RedirectURI, "payload-1")
		require.NoError(t, err)

		code, state := env.RunFlow(ctx, t, authURL, client.RedirectURI, hydraTestSubject, hydraTestClaims)
		claims, payload, err := oidcAuth.ClaimsFromAuthCode(ctx, state, code)
		require.NoError(t, err)
		require.Equal(t, "payload-1", payload)
		require.Equal(t, hydraTestSubject, claims.Values["subject"])
		require.Equal(t, []string{hydraTestGroup}, claims.Lists["groups"])
	})

	t.Run("oidc type rejects a code a second time", func(t *testing.T) {
		authURL, err := oidcAuth.GetAuthCodeURL(ctx, client.RedirectURI, nil)
		require.NoError(t, err)

		code, state := env.RunFlow(ctx, t, authURL, client.RedirectURI, hydraTestSubject, hydraTestClaims)
		_, _, err = oidcAuth.ClaimsFromAuthCode(ctx, state, code)
		require.NoError(t, err)
		_, _, err = oidcAuth.ClaimsFromAuthCode(ctx, state, code)
		var loginErr *ProviderLoginFailedError
		require.True(t, errors.As(err, &loginErr), "got %v", err)
	})

	t.Run("jwt type with the keys of the discovery document", func(t *testing.T) {
		//nolint:contextcheck // New has no context parameter. It reads the discovery document with its own context.
		jwtAuth, err := New(&Config{
			Type:              TypeJWT,
			OIDCDiscoveryURL:  env.Issuer,
			BoundAudiences:    []string{client.ID},
			BoundIssuer:       env.Issuer,
			ClaimMappings:     map[string]string{"sub": "subject"},
			ListClaimMappings: map[string]string{"groups": "groups"},
		}, logging.NewDiscard())
		require.NoError(t, err)
		defer jwtAuth.Stop()

		idToken := env.IDToken(ctx, t, client, hydraTestSubject, hydraTestClaims)
		claims, err := jwtAuth.ClaimsFromJWT(ctx, idToken)
		require.NoError(t, err)
		require.Equal(t, hydraTestSubject, claims.Values["subject"])
		require.Equal(t, []string{hydraTestGroup}, claims.Lists["groups"])

		_, err = jwtAuth.ClaimsFromJWT(ctx, idToken[:len(idToken)-4]+"AAAA")
		require.Error(t, err, "a token with a changed signature must fail")
	})

	t.Run("jwt type rejects another audience", func(t *testing.T) {
		//nolint:contextcheck // New has no context parameter. It reads the discovery document with its own context.
		jwtAuth, err := New(&Config{
			Type:             TypeJWT,
			OIDCDiscoveryURL: env.Issuer,
			BoundAudiences:   []string{"another-client"},
		}, logging.NewDiscard())
		require.NoError(t, err)
		defer jwtAuth.Stop()

		_, err = jwtAuth.ClaimsFromJWT(ctx, env.IDToken(ctx, t, client, hydraTestSubject, hydraTestClaims))
		require.Error(t, err)
	})
}
