// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package oidcauthtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	testing "github.com/infrashift/openmiso/lib/testinf"
)

// Hydra holds the addresses of a real Ory Hydra server for the tests of the
// OIDC and JWT auth methods. The tests use it only when two environment
// variables give the addresses:
//
//	MISO_TEST_OIDC_ISSUER     the issuer URL, for example http://127.0.0.1:5744/
//	MISO_TEST_OIDC_ADMIN_URL  the admin API, for example http://127.0.0.1:5745
//
// scripts/oidc-test-idp.sh starts a Hydra for the tests and prints these
// variables. The tests accept the login and the consent requests through the
// admin API, so no browser and no login user interface are necessary.
type Hydra struct {
	// Issuer is the issuer URL. It is also the discovery URL.
	Issuer string
	// AdminURL is the address of the admin API.
	AdminURL string
}

// HydraClient is an OAuth2 client that a test made in Hydra.
type HydraClient struct {
	ID          string
	Secret      string
	RedirectURI string
}

// HydraFromEnv returns the Hydra addresses, or skips the test.
func HydraFromEnv(t testing.T) *Hydra {
	t.Helper()
	env := &Hydra{
		Issuer:   os.Getenv("MISO_TEST_OIDC_ISSUER"),
		AdminURL: strings.TrimSuffix(os.Getenv("MISO_TEST_OIDC_ADMIN_URL"), "/"),
	}
	if env.Issuer == "" || env.AdminURL == "" {
		t.Skip("set MISO_TEST_OIDC_ISSUER and MISO_TEST_OIDC_ADMIN_URL to run the Hydra tests (scripts/oidc-test-idp.sh)")
	}
	return env
}

// NewClient makes an OAuth2 client for the auth code flow.
// The test deletes the client at the end.
func (env *Hydra) NewClient(ctx context.Context, t testing.T) HydraClient {
	t.Helper()
	suffix := make([]byte, 8)
	_, err := rand.Read(suffix)
	require.NoError(t, err)
	secret := make([]byte, 24)
	_, err = rand.Read(secret)
	require.NoError(t, err)

	c := HydraClient{
		ID:          "miso-oidc-test-" + hex.EncodeToString(suffix),
		Secret:      hex.EncodeToString(secret),
		RedirectURI: "http://127.0.0.1:8550/oidc/callback",
	}
	body := map[string]any{
		"client_id":                  c.ID,
		"client_name":                "OpenMiso OIDC test",
		"client_secret":              c.Secret,
		"grant_types":                []string{"authorization_code"},
		"response_types":             []string{"code"},
		"redirect_uris":              []string{c.RedirectURI},
		"scope":                      "openid profile",
		"token_endpoint_auth_method": "client_secret_basic",
		"skip_consent":               false,
	}
	status, out := env.admin(ctx, t, http.MethodPost, "/admin/clients", body)
	require.Equal(t, http.StatusCreated, status, "%.300s", out)

	t.Cleanup(func() {
		// The test context ends before the cleanup, so remove its cancel.
		delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer delCancel()
		status, out := env.admin(delCtx, t, http.MethodDelete, "/admin/clients/"+url.PathEscape(c.ID), nil)
		if status != http.StatusNoContent {
			t.Logf("could not delete the Hydra client %s: status %d: %.300s", c.ID, status, out)
		}
	})
	return c
}

// RunFlow follows the auth URL. It accepts the login request for
// the subject and the consent request with the ID token claims through the
// admin API. It returns the code and the state that Hydra sends to the
// redirect URI.
func (env *Hydra) RunFlow(ctx context.Context, t testing.T, authURL, redirectURI, subject string, idTokenClaims map[string]any) (code, state string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	browser := &http.Client{
		Jar:     jar,
		Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	next := authURL
	// The flow has at most 8 redirects: auth, login, auth, consent, auth and
	// the redirect URI.
	for step := 0; step < 8; step++ {
		if strings.HasPrefix(next, redirectURI) {
			u, err := url.Parse(next)
			require.NoError(t, err)
			q := u.Query()
			require.Empty(t, q.Get("error"), "Hydra error: %s", q.Get("error_description"))
			require.NotEmpty(t, q.Get("code"))
			return q.Get("code"), q.Get("state")
		}
		u, err := url.Parse(next)
		require.NoError(t, err)
		switch {
		case u.Query().Get("login_challenge") != "":
			next = env.acceptLogin(ctx, t, u.Query().Get("login_challenge"), subject)
			continue
		case u.Query().Get("consent_challenge") != "":
			next = env.acceptConsent(ctx, t, u.Query().Get("consent_challenge"), idTokenClaims)
			continue
		}
		next = followOnce(ctx, t, browser, next)
	}
	t.Fatalf("the flow did not reach the redirect URI %s", redirectURI)
	return "", ""
}

// followOnce sends a GET request and returns the Location of the redirect.
func followOnce(ctx context.Context, t testing.T, browser *http.Client, target string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	require.NoError(t, err)
	resp, err := browser.Do(req)
	require.NoError(t, err)
	_, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	closeErr := resp.Body.Close()
	require.NoError(t, copyErr)
	require.NoError(t, closeErr)
	require.True(t, resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther,
		"GET %s: status %d", target, resp.StatusCode)
	loc, err := resp.Location()
	require.NoError(t, err)
	return loc.String()
}

// acceptLogin accepts a login request for the subject.
func (env *Hydra) acceptLogin(ctx context.Context, t testing.T, challenge, subject string) string {
	t.Helper()
	status, out := env.admin(ctx, t, http.MethodPut,
		"/admin/oauth2/auth/requests/login/accept?login_challenge="+url.QueryEscape(challenge),
		map[string]any{"subject": subject, "remember": false})
	require.Equal(t, http.StatusOK, status)
	return redirectTo(t, out)
}

// acceptConsent accepts a consent request. It puts the claims in the ID
// token.
func (env *Hydra) acceptConsent(ctx context.Context, t testing.T, challenge string, idTokenClaims map[string]any) string {
	t.Helper()
	status, out := env.admin(ctx, t, http.MethodGet,
		"/admin/oauth2/auth/requests/consent?consent_challenge="+url.QueryEscape(challenge), nil)
	require.Equal(t, http.StatusOK, status)
	var req struct {
		RequestedScope    []string `json:"requested_scope"`
		RequestedAudience []string `json:"requested_access_token_audience"`
	}
	require.NoError(t, json.Unmarshal(out, &req))

	status, out = env.admin(ctx, t, http.MethodPut,
		"/admin/oauth2/auth/requests/consent/accept?consent_challenge="+url.QueryEscape(challenge),
		map[string]any{
			"grant_scope":                 req.RequestedScope,
			"grant_access_token_audience": req.RequestedAudience,
			"remember":                    false,
			"session": map[string]any{
				"id_token": idTokenClaims,
			},
		})
	require.Equal(t, http.StatusOK, status)
	return redirectTo(t, out)
}

// IDToken runs a flow with its own state and nonce, and exchanges the code
// for the raw ID token.
func (env *Hydra) IDToken(ctx context.Context, t testing.T, client HydraClient, subject string, idTokenClaims map[string]any) string {
	t.Helper()
	discovery := strings.TrimSuffix(env.Issuer, "/")
	conf := oauth2.Config{
		ClientID:     client.ID,
		ClientSecret: client.Secret,
		RedirectURL:  client.RedirectURI,
		Endpoint: oauth2.Endpoint{
			AuthURL:   discovery + "/oauth2/auth",
			TokenURL:  discovery + "/oauth2/token",
			AuthStyle: oauth2.AuthStyleInHeader,
		},
		Scopes: []string{"openid", "profile"},
	}
	state := make([]byte, 16)
	_, err := rand.Read(state)
	require.NoError(t, err)
	authURL := conf.AuthCodeURL(hex.EncodeToString(state),
		oauth2.SetAuthURLParam("nonce", hex.EncodeToString(state)))

	code, gotState := env.RunFlow(ctx, t, authURL, client.RedirectURI, subject, idTokenClaims)
	require.Equal(t, hex.EncodeToString(state), gotState)

	tok, err := conf.Exchange(ctx, code)
	require.NoError(t, err)
	idToken, ok := tok.Extra("id_token").(string)
	require.True(t, ok, "the token response has no id_token")
	return idToken
}

// redirectTo reads the redirect_to field of a Hydra admin response.
func redirectTo(t testing.T, body []byte) string {
	t.Helper()
	var out struct {
		RedirectTo string `json:"redirect_to"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	require.NotEmpty(t, out.RedirectTo)
	return out.RedirectTo
}

// admin sends one request to the Hydra admin API. It returns the status and
// the body.
func (env *Hydra) admin(ctx context.Context, t testing.T, method, path string, body any) (status int, out []byte) {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, env.AdminURL+path, reader)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err, "%s %s", method, path)
	out, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	closeErr := resp.Body.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	if resp.StatusCode >= 300 {
		t.Logf("Hydra admin %s %s: status %d: %s", method, path, resp.StatusCode, fmt.Sprintf("%.300s", out))
	}
	return resp.StatusCode, out
}
