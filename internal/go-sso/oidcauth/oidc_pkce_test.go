// SPDX-License-Identifier: MPL-2.0

package oidcauth

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
)

// openAuthURL sends the URL to the provider, as a browser does. It returns the
// query of the redirect.
func openAuthURL(t *testing.T, srv *oidcauthtest.Server, authURL string) url.Values {
	t.Helper()
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM([]byte(srv.CACert())))
	browser := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, authURL, http.NoBody)
	require.NoError(t, err)
	resp, err := browser.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	target, err := resp.Location()
	require.NoError(t, err)
	return target.Query()
}

func TestOIDC_PKCE(t *testing.T) {
	t.Parallel()
	for name, usePKCE := range map[string]bool{"with": true, "without": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			oa, srv := setupForOIDC(t)
			oa.config.OIDCClientUsePKCE = usePKCE
			srv.SetExpectedAuthCode("abc")
			authURL, err := oa.GetAuthCodeURL(t.Context(), "https://example.com", "payload")
			require.NoError(t, err)
			require.Equal(t, usePKCE, strings.Contains(authURL, "code_challenge="))
			srv.SetCustomClaims(sampleClaims(getQueryParam(t, authURL, "nonce")))

			query := openAuthURL(t, srv, authURL)
			_, payload, err := oa.ClaimsFromAuthCode(t.Context(), query.Get("state"), query.Get("code"))
			require.NoError(t, err)
			require.Equal(t, "payload", payload)

			// The state operates only one time.
			_, _, err = oa.ClaimsFromAuthCode(t.Context(), query.Get("state"), query.Get("code"))
			require.ErrorContains(t, err, "Expired or missing OAuth state")
		})
	}
}

// TestOIDC_PKCE_OtherVerifier checks that a code is of no use to another login.
func TestOIDC_PKCE_OtherVerifier(t *testing.T) {
	t.Parallel()
	oa, srv := setupForOIDC(t)
	oa.config.OIDCClientUsePKCE = true
	srv.SetExpectedAuthCode("abc")
	first, err := oa.GetAuthCodeURL(t.Context(), "https://example.com", nil)
	require.NoError(t, err)
	second, err := oa.GetAuthCodeURL(t.Context(), "https://example.com", nil)
	require.NoError(t, err)
	stolen := openAuthURL(t, srv, first).Get("code")
	_, _, err = oa.ClaimsFromAuthCode(t.Context(), getQueryParam(t, second, "state"), stolen)
	require.ErrorContains(t, err, "bad code_verifier")
}

// TestOIDC_UserInfoSubject checks that a login refuses the claims of another user.
func TestOIDC_UserInfoSubject(t *testing.T) {
	t.Parallel()
	for _, subject := range []string{"another-user", ""} {
		oa, srv := setupForOIDC(t)
		srv.SetUserInfoSubject(subject)
		srv.SetExpectedAuthCode("abc")
		authURL, err := oa.GetAuthCodeURL(t.Context(), "https://example.com", nil)
		require.NoError(t, err)
		srv.SetCustomClaims(sampleClaims(getQueryParam(t, authURL, "nonce")))
		_, _, err = oa.ClaimsFromAuthCode(t.Context(), getQueryParam(t, authURL, "state"), "abc")
		require.ErrorContains(t, err, "subject of the userinfo")
		var refused *TokenVerificationFailedError
		require.ErrorAs(t, err, &refused)
	}
}

func TestOIDC_StateLimit(t *testing.T) {
	t.Parallel()
	oa, _ := setupForOIDC(t)
	for range maxOIDCStates {
		_, _, err := oa.createOIDCState("https://example.com", "", nil)
		require.NoError(t, err)
	}
	_, err := oa.GetAuthCodeURL(t.Context(), "https://example.com", nil)
	require.ErrorContains(t, err, "too many logins")
}
