// SPDX-License-Identifier: MPL-2.0

package login

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/internal/go-sso/oidcauth/oidcauthtest"
	"github.com/infrashift/openmiso/sdk/freeport"
)

// testBrowser follows the authorization URL, as the browser of the user does.
type testBrowser struct {
	t        *testing.T
	provider *oidcauthtest.Server
	before   func(redirectURI string)
	page     string
}

func (b *testBrowser) get(ctx context.Context, target string) (status int, body string) {
	pool := x509.NewCertPool()
	require.True(b.t, pool.AppendCertsFromPEM([]byte(b.provider.CACert())))
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	require.NoError(b.t, err)
	resp, err := client.Do(req)
	require.NoError(b.t, err)
	data, err := io.ReadAll(resp.Body)
	require.NoError(b.t, err)
	require.NoError(b.t, resp.Body.Close())
	return resp.StatusCode, string(data)
}

func (b *testBrowser) open(ctx context.Context, target string) error {
	u, err := url.Parse(target)
	require.NoError(b.t, err)
	b.provider.SetCustomClaims(map[string]interface{}{
		"nonce": u.Query().Get("nonce"), "groups": []string{"miso-operators"},
	})
	if b.before != nil {
		b.before(u.Query().Get("redirect_uri"))
	}
	_, b.page = b.get(ctx, target)
	return errors.New("no desktop")
}

func TestLoginCommand_oidc(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := newTestAgent(t)
	client := a.Client()
	provider := oidcauthtest.Start(t)
	provider.SetClientCreds("miso", "client-password")
	provider.SetExpectedAuthCode("code-1")
	listen := fmt.Sprintf("localhost:%d", freeport.GetOne(t))
	redirectURI := "http://" + listen + oidcCallbackPath
	provider.SetAllowedRedirectURIs([]string{redirectURI})

	config := &api.OIDCAuthMethodConfig{
		OIDCDiscoveryURL: provider.Addr(), OIDCDiscoveryCACert: provider.CACert(),
		OIDCClientID: "miso", OIDCClientSecret: "client-password",
		AllowedRedirectURIs: []string{redirectURI}, JWTSupportedAlgs: []string{"ES256"},
		ListClaimMappings: map[string]string{"groups": "groups"},
	}
	write := &api.WriteOptions{Token: "root"}
	_, _, err := client.ACL().AuthMethodCreate(&api.ACLAuthMethod{
		Name: "sso", Type: "oidc", MaxTokenTTL: 5 * time.Minute, Config: config.RenderToConfig(),
	}, write)
	require.NoError(t, err)
	_, _, err = client.ACL().BindingRuleCreate(&api.ACLBindingRule{
		AuthMethod: "sso", BindType: api.BindingRuleBindTypeService, BindName: "operator", Selector: `"miso-operators" in list.groups`,
	}, write)
	require.NoError(t, err)

	run := func(browser *testBrowser, extra ...string) (code int, ui *cli.MockUi, sink string) {
		ui = cli.NewMockUi()
		command := New(ui)
		command.openBrowser = browser.open
		sink = filepath.Join(t.TempDir(), "miso.token")
		args := append([]string{
			"-http-addr=" + a.HTTPAddr(), "-token=root", "-method=sso", "-type=oidc", "-meta=host=laptop",
			"-oidc-callback-listen-addr=" + listen, "-token-sink-file=" + sink,
		}, extra...)
		return command.Run(args), ui, sink
	}

	t.Run("login", func(t *testing.T) {
		browser := &testBrowser{t: t, provider: provider}
		// Another page sends a request with another state first.
		browser.before = func(target string) {
			require.Equal(t, redirectURI, target)
			status, page := browser.get(t.Context(), target+"?state=<b>bad&code=code-2")
			require.Equal(t, http.StatusBadRequest, status)
			require.NotContains(t, page, "<b>")
		}
		code, ui, sink := run(browser)
		require.Zero(t, code, ui.ErrorWriter.String())
		require.Contains(t, ui.OutputWriter.String(), provider.Addr()+"/auth?")
		require.Contains(t, ui.ErrorWriter.String(), "Open the URL by hand")
		require.Contains(t, browser.page, "complete")
		secret := readSinkFile(t, sink)
		require.Len(t, secret, 36)
		require.NotContains(t, ui.OutputWriter.String()+ui.ErrorWriter.String()+browser.page, secret)
		token, _, err := client.ACL().TokenReadSelf(&api.QueryOptions{Token: secret})
		require.NoError(t, err)
		require.Equal(t, `token created via OIDC login: {"host":"laptop"}`, token.Description)
		require.Equal(t, "operator", token.ServiceIdentities[0].ServiceName)
	})
	t.Run("the provider refuses", func(t *testing.T) {
		provider.SetExpectedAuthCode("")
		defer provider.SetExpectedAuthCode("code-1")
		browser := &testBrowser{t: t, provider: provider}
		code, ui, sink := run(browser)
		require.Equal(t, 1, code)
		require.Contains(t, ui.ErrorWriter.String(), "access_denied")
		require.Contains(t, browser.page, "refused")
		require.NoFileExists(t, sink)
	})
	t.Run("incorrect flags", func(t *testing.T) {
		for flag, want := range map[string]string{
			"-bearer-token-file=x":               "Cannot use",
			"-oidc-callback-listen-addr=8550":    "oidc-callback-listen-addr",
			"-method=other":                      "not found",
			"-oidc-callback-listen-addr=[::1]:0": "unauthorized redirect_uri",
		} {
			code, ui, sink := run(&testBrowser{t: t, provider: provider}, flag)
			require.Equal(t, 1, code, flag)
			require.Contains(t, ui.ErrorWriter.String(), want, flag)
			require.NoFileExists(t, sink)
		}
	})
}

func TestStateOf(t *testing.T) {
	t.Parallel()
	state, err := stateOf("https://idp.example.com/auth?state=abc")
	require.NoError(t, err)
	require.Equal(t, "abc", state)
	for _, bad := range []string{"", "file:///etc/passwd?state=a", "--help?state=a", "https://idp.example.com/auth", "://"} {
		_, err := stateOf(bad)
		require.Error(t, err, bad)
	}
}
