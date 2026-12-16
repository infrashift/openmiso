// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/go-metrics"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/auth"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/structs"
)

const (
	// oidcTimeout is the maximum time of the requests to the provider.
	oidcTimeout = 30 * time.Second

	// The leader keeps these values in its memory until the callback, and a
	// request for the authorization URL has no token. So they have a limit.
	maxOIDCNonceBytes = 256
	maxOIDCMetaBytes  = 4096
)

// oidcMethodType is the type of an auth method for a login in a browser.
const oidcMethodType = "oidc"

// oidcLogin is the data of a login that the leader keeps until the callback.
type oidcLogin struct {
	clientNonce string
	description string
}

// OIDCAuthURL starts an OIDC login (ADR-0029). It gives the URL of the provider
// that the user opens in a browser.
func (a *ACL) OIDCAuthURL(args *structs.ACLOIDCAuthURLRequest, reply *structs.ACLOIDCAuthURLResponse) error {
	if args.Params == nil {
		return errors.New("Invalid OIDC login request: Missing auth parameters") //nolint:staticcheck // ST1005: the same form as ACL.Login.
	}
	if err := a.checkLoginRequest(args.Token, &args.Params.EnterpriseMeta); err != nil {
		return err
	}
	if done, err := a.srv.ForwardRPC("ACL.OIDCAuthURL", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{"acl", "oidc", "auth_url"}, time.Now()) //nolint:goconst // the parts of a metric name.

	description, err := auth.BuildTokenDescription("token created via OIDC login", args.Params.Meta)
	if err != nil {
		return err
	}
	if len(args.Params.ClientNonce) > maxOIDCNonceBytes || len(description) > maxOIDCMetaBytes {
		return acl.PermissionDeniedError{Cause: "the client nonce or the metadata of the login is too large"}
	}
	_, validator, err := a.loadOIDCMethod(args.Params.AuthMethod, &args.Params.EnterpriseMeta)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), oidcTimeout)
	defer cancel()
	login := &oidcLogin{clientNonce: args.Params.ClientNonce, description: description}
	reply.AuthURL, err = validator.AuthCodeURL(ctx, args.Params.RedirectURI, login)
	if err != nil {
		return acl.PermissionDeniedError{Cause: err.Error()}
	}
	return nil
}

// OIDCCallback completes an OIDC login. It exchanges the code of the provider for
// the claims of the user, and makes a token from the binding rules.
func (a *ACL) OIDCCallback(args *structs.ACLOIDCCallbackRequest, reply *structs.ACLToken) error {
	if args.Params == nil {
		return errors.New("Invalid OIDC login request: Missing auth parameters") //nolint:staticcheck // ST1005: the same form as ACL.Login.
	}
	if err := a.checkLoginRequest(args.Token, &args.Params.EnterpriseMeta); err != nil {
		return err
	}
	if done, err := a.srv.ForwardRPC("ACL.OIDCCallback", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{"acl", "oidc", "callback"}, time.Now())

	method, validator, err := a.loadOIDCMethod(args.Params.AuthMethod, &args.Params.EnterpriseMeta)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), oidcTimeout)
	defer cancel()
	identity, payload, err := validator.ValidateCallback(ctx, args.Params.State, args.Params.Code)
	if err != nil {
		// The error can have text from the provider, so only the log has it.
		a.logger.Warn("OIDC login failed", "auth_method", method.Name, "error", err)
		return acl.PermissionDeniedError{Cause: "the OIDC login failed or is too old, so start the login again"}
	}
	login, ok := payload.(*oidcLogin)
	if !ok || subtle.ConstantTimeCompare([]byte(login.clientNonce), []byte(args.Params.ClientNonce)) != 1 {
		return acl.PermissionDeniedError{Cause: "the client nonce does not agree with the start of the login"}
	}
	token, err := a.srv.aclLogin().TokenForVerifiedIdentity(identity, method, login.description)
	if err != nil {
		return err
	}
	*reply = *token
	return nil
}

// checkLoginRequest does the checks that each login has before the forward.
func (a *ACL) checkLoginRequest(token string, meta *acl.EnterpriseMeta) error {
	if err := a.aclPreCheck(); err != nil {
		return err
	}
	if !a.srv.LocalTokensEnabled() {
		return errAuthMethodsRequireTokenReplication
	}
	if token != "" {
		return errors.New("do not provide a token when logging in")
	}
	return a.srv.validateEnterpriseRequest(meta, true)
}

// loadOIDCMethod gives the auth method name and its validator. It refuses an auth
// method that does not use a browser.
func (a *ACL) loadOIDCMethod(name string, meta *acl.EnterpriseMeta) (*structs.ACLAuthMethod, authmethod.BrowserValidator, error) {
	method, validator, err := a.srv.loadAuthMethod(name, meta)
	if err != nil {
		return nil, nil, err
	}
	browser, ok := validator.(authmethod.BrowserValidator)
	if !ok || method.Type != oidcMethodType {
		return nil, nil, acl.PermissionDeniedError{Cause: fmt.Sprintf("auth method %q does not have the type oidc", name)}
	}
	return method, browser, nil
}
