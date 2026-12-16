// SPDX-License-Identifier: MPL-2.0

package login

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"time"

	"github.com/hashicorp/go-uuid"

	"github.com/infrashift/openmiso/api"
)

const (
	oidcCallbackPath = "/oidc/callback"

	// oidcLoginTimeout is the maximum time of the login in the browser. The
	// servers keep the start of a login for the same time.
	oidcLoginTimeout = 10 * time.Minute
)

// oidcAnswer is the answer of the provider that the browser brings.
type oidcAnswer struct {
	code string
	err  error
}

// oidcLogin gets an ACL token with a login in the browser (ADR-0029). It writes
// the SecretID of the token to the sink file.
func (c *cmd) oidcLogin() int {
	if c.bearerTokenFile != "" || c.aws.autoBearerToken {
		c.UI.Error("Cannot use '-bearer-token-file' or '-aws-auto-bearer-token' with '-type=oidc'")
		return 1
	}
	client, ok := c.clientWithoutToken()
	if !ok {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), oidcLoginTimeout)
	defer cancel()
	token, err := c.browserLogin(ctx, client)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error logging in: %s", err))
		return 1
	}
	if err := c.writeToSink(token); err != nil {
		c.UI.Error(fmt.Sprintf("Error writing token to file sink: %s", err))
		return 1
	}
	return 0
}

// browserLogin starts the login, waits for the answer of the provider on the
// callback address, and completes the login.
func (c *cmd) browserLogin(ctx context.Context, client *api.Client) (token *api.ACLToken, err error) {
	listener, redirectURI, err := listenForCallback(ctx, c.oidcListenAddr)
	if err != nil {
		return nil, err
	}
	// The server closes the listener before, so a second close gives an error.
	defer listener.Close() //nolint:errcheck // the same reason.

	nonce, err := uuid.GenerateUUID()
	if err != nil {
		return nil, err
	}
	method := c.authMethodName
	options := (&api.WriteOptions{}).WithContext(ctx)
	start := &api.ACLOIDCAuthURLParams{AuthMethod: method, RedirectURI: redirectURI, ClientNonce: nonce, Meta: c.meta}
	authURL, _, err := client.ACL().OIDCAuthURL(start, options) //nolint:contextcheck // the options hold the context.
	if err != nil {
		return nil, err
	}
	state, err := stateOf(authURL)
	if err != nil {
		return nil, err
	}
	code, err := c.waitForCode(ctx, listener, authURL, state)
	if err != nil {
		return nil, err
	}
	finish := &api.ACLOIDCCallbackParams{AuthMethod: method, State: state, Code: code, ClientNonce: nonce}
	token, _, err = client.ACL().OIDCCallback(finish, options) //nolint:contextcheck // the options hold the context.
	return token, err
}

// listenForCallback listens on addr. It gives the redirect URI of the listener.
func listenForCallback(ctx context.Context, addr string) (listener net.Listener, redirectURI string, err error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, "", fmt.Errorf("the address of '-oidc-callback-listen-addr' is not correct: %w", err)
	}
	listener, err = (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("listen for the callback: %w", err)
	}
	// The port of the address can be 0, so use the port of the listener.
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return nil, "", errors.Join(err, listener.Close())
	}
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(host, port), Path: oidcCallbackPath}
	return listener, target.String(), nil
}

// waitForCode opens the URL in the browser and waits for the code that the
// provider sends to the listener.
func (c *cmd) waitForCode(ctx context.Context, listener net.Listener, authURL, state string) (code string, err error) {
	answers := make(chan oidcAnswer, 1)
	server := &http.Server{Handler: callbackHandler(state, answers), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if serveErr := server.Serve(listener); !errors.Is(serveErr, http.ErrServerClosed) {
			sendAnswer(answers, oidcAnswer{err: fmt.Errorf("listen for the callback: %w", serveErr)})
		}
	}()
	defer func() {
		// Shutdown lets the browser get the result page.
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if stopErr := server.Shutdown(stopCtx); stopErr != nil {
			c.UI.Warn(fmt.Sprintf("Could not stop the callback server: %s", stopErr))
		}
	}()

	c.UI.Output("Complete the login via your OIDC provider. Launching browser to:")
	c.UI.Output("")
	c.UI.Output("    " + authURL)
	c.UI.Output("")
	if err := c.openBrowser(ctx, authURL); err != nil {
		c.UI.Warn(fmt.Sprintf("Could not open a browser (%s). Open the URL by hand.", err))
	}
	select {
	case <-ctx.Done():
		return "", errors.New("the login took too much time")
	case answer := <-answers:
		return answer.code, answer.err
	}
}

// stateOf gives the state in the authorization URL. The URL must be an HTTP URL,
// because the command gives it to another program.
func stateOf(authURL string) (string, error) {
	u, err := url.Parse(authURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Query().Get("state") == "" {
		return "", errors.New("the server gave an authorization URL that is not correct")
	}
	return u.Query().Get("state"), nil
}

// callbackHandler gets the answer of the provider. It ignores a request with
// another state, so that another web page cannot stop or change the login. The
// page has no text from the request.
func callbackHandler(state string, answers chan<- oidcAnswer) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+oidcCallbackPath, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		query := req.URL.Query()
		text := "The browser part of the login is complete. Close this page and go back to the terminal.\n"
		switch {
		case query.Get("state") != state:
			w.WriteHeader(http.StatusBadRequest)
			text = "This is not the login that the command started.\n"
		case query.Get("code") == "":
			text = "The provider refused the login. Go back to the terminal.\n"
			sendAnswer(answers, oidcAnswer{err: fmt.Errorf("the provider refused the login: %q %q",
				query.Get("error"), query.Get("error_description"))})
		default:
			sendAnswer(answers, oidcAnswer{code: query.Get("code")})
		}
		_, _ = w.Write([]byte(text)) //nolint:errcheck // the browser can be gone. semscope: allow(NASA-P10-07) the same reason.
	})
	return mux
}

// sendAnswer keeps the first answer and drops the others.
func sendAnswer(answers chan<- oidcAnswer, answer oidcAnswer) {
	select {
	case answers <- answer:
	default:
	}
}

// startBrowser opens the URL in the browser of the desktop. Without a desktop, it
// gives an error, because xdg-open can then start a browser in the terminal.
func startBrowser(ctx context.Context, target string) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop")
	}
	// The browser must continue after the end of the command.
	command := exec.CommandContext(context.WithoutCancel(ctx), "xdg-open", target) //nolint:gosec // G204: stateOf accepts only an HTTP URL.
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
