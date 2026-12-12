// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"cloud.google.com/go/compute/metadata"
	"github.com/openbao/openbao/api/v2"
	"google.golang.org/api/iamcredentials/v1"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// The GCP auth method of OpenBao is an external plugin (openbao-plugins,
// auth/gcp). Its login API is "auth/<mount>/login" with the fields "role" and
// "jwt". The JWT proves the identity of a GCP service account. This file
// writes the login request from the public documents of the plugin
// (ADR-0001, ADR-0017).

const (
	// gcpLoginTypeIAM signs a JWT with the IAM Credentials API.
	gcpLoginTypeIAM = "iam"
	// gcpLoginTypeGCE reads an identity token from the GCE metadata server.
	gcpLoginTypeGCE = "gce"
	// gcpDefaultMountPath is the mount path of the GCP auth method when the
	// configuration does not give one.
	gcpDefaultMountPath = "gcp"
	// gcpParamRole and gcpParamJWT are the fields of the login request.
	gcpParamRole = "role"
	gcpParamJWT  = "jwt"
	// gcpJWTLifetime is the lifetime of an IAM JWT. The plugin refuses a JWT
	// with a lifetime of more than 15 minutes by default.
	gcpJWTLifetime = 10 * time.Minute
)

// gcpCloud holds the calls to GCP. The tests replace it.
type gcpCloud interface {
	// signJWT signs a JWT payload for a service account with the IAM
	// Credentials API. It returns the signed JWT.
	signJWT(ctx context.Context, serviceAccount, payload string) (string, error)
	// metadata reads a path from the GCE metadata server.
	metadata(ctx context.Context, path string) (string, error)
}

// gcpAPI is the gcpCloud that calls the GCP APIs.
type gcpAPI struct{}

// metadata reads a path from the GCE metadata server.
func (gcpAPI) metadata(ctx context.Context, path string) (string, error) {
	return metadata.GetWithContext(ctx, path)
}

// gcpAuth is a VaultAuthenticator for the GCP auth method.
type gcpAuth struct {
	mountPath      string
	role           string
	loginType      string
	serviceAccount string
	cloud          gcpCloud
}

// NewGCPAuthClient returns a VaultAuthenticator that logs in to OpenBao with
// the GCP auth method.
func NewGCPAuthClient(authMethod *structs.VaultAuthMethod) (VaultAuthenticator, error) {
	// When the configuration has a JWT, send it to the login API without
	// a change.
	if legacyCheck(authMethod.Params, gcpParamJWT) {
		return NewVaultAPIAuthClient(authMethod, ""), nil
	}

	params, err := toMapStringString(authMethod.Params)
	if err != nil {
		return nil, fmt.Errorf("misconfiguration of GCP auth parameters: %w", err)
	}
	auth := &gcpAuth{
		mountPath:      authMethod.MountPath,
		role:           params[gcpParamRole],
		loginType:      params["type"],
		serviceAccount: params["service_account_email"],
		cloud:          gcpAPI{},
	}
	if auth.mountPath == "" {
		auth.mountPath = gcpDefaultMountPath
	}
	if auth.loginType == "" {
		auth.loginType = gcpLoginTypeIAM
	}
	if err := auth.check(); err != nil {
		return nil, fmt.Errorf("failed to create a new GCP auth client: %w", err)
	}
	return auth, nil
}

// check makes sure that the settings of the client are correct.
func (a *gcpAuth) check() error {
	if a.role == "" {
		return errors.New("the parameter \"role\" is necessary")
	}
	switch a.loginType {
	case gcpLoginTypeIAM:
		if a.serviceAccount == "" {
			return errors.New("the parameter \"service_account_email\" is necessary for the iam type")
		}
	case gcpLoginTypeGCE:
	default:
		return fmt.Errorf("the parameter \"type\" must be %q or %q, not %q", gcpLoginTypeIAM, gcpLoginTypeGCE, a.loginType)
	}
	return nil
}

// Login gets a JWT for the role and sends it to the login API.
func (a *gcpAuth) Login(ctx context.Context, client *api.Client) (*api.Secret, error) {
	assert.That(ctx != nil, "gcpAuth.Login needs a context")
	jwt, err := a.jwt(ctx, time.Now())
	if err != nil {
		return nil, fmt.Errorf("GCP auth: %w", err)
	}
	return client.Logical().WriteWithContext(ctx, fmt.Sprintf("auth/%s/login", a.mountPath), map[string]any{
		gcpParamRole: a.role,
		gcpParamJWT:  jwt,
	})
}

// jwt returns a signed JWT for the login type. now is the current time.
func (a *gcpAuth) jwt(ctx context.Context, now time.Time) (string, error) {
	if a.loginType == gcpLoginTypeGCE {
		// The "aud" claim of a GCE identity token is "http://vault/<role>".
		path := "instance/service-accounts/default/identity?audience=" +
			url.QueryEscape("http://vault/"+a.role) + "&format=full"
		token, err := a.cloud.metadata(ctx, path)
		if err != nil {
			return "", fmt.Errorf("could not read the identity token from the GCE metadata server: %w", err)
		}
		return token, nil
	}

	// The "aud" claim of an IAM JWT is "vault/<role>". The subject is the
	// service account.
	payload, err := json.Marshal(map[string]any{
		"aud": "vault/" + a.role,
		"sub": a.serviceAccount,
		"exp": now.Add(gcpJWTLifetime).Unix(),
	})
	if err != nil {
		return "", err
	}
	token, err := a.cloud.signJWT(ctx, a.serviceAccount, string(payload))
	if err != nil {
		return "", fmt.Errorf("could not sign the JWT for %s: %w", a.serviceAccount, err)
	}
	return token, nil
}

// signJWT signs a JWT payload with the IAM Credentials API. It uses the
// application default credentials.
func (gcpAPI) signJWT(ctx context.Context, serviceAccount, payload string) (string, error) {
	svc, err := iamcredentials.NewService(ctx)
	if err != nil {
		return "", err
	}
	resp, err := svc.Projects.ServiceAccounts.SignJwt(
		"projects/-/serviceAccounts/"+serviceAccount,
		&iamcredentials.SignJwtRequest{Payload: payload},
	).Context(ctx).Do()
	if err != nil {
		return "", err
	}
	return resp.SignedJwt, nil
}
