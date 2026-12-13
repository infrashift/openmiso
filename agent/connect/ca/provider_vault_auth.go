// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"context"
	"fmt"

	"github.com/openbao/openbao/api/v2"

	"github.com/infrashift/openmiso/agent/structs"
)

// VaultAuthenticator is the interface that logs in to Vault with an auth method.
type VaultAuthenticator interface {
	// Login to Vault and return a Vault token.
	Login(ctx context.Context, client *api.Client) (*api.Secret, error)
}

// LoginDataGeneratorFn makes the login data of a Vault login API request.
//
// semscope: allow(NASA-P10-09) each auth method gives its own login data generator.
type LoginDataGeneratorFn func(authMethod *structs.VaultAuthMethod) (map[string]any, error)

// semscope: allow(NASA-P10-06) a compile-time check that VaultAuthClient is a VaultAuthenticator
var _ VaultAuthenticator = (*VaultAuthClient)(nil)

// VaultAuthClient is a VaultAuthenticator that logs into Vault through the /auth/<method>/login API.
type VaultAuthClient struct {
	// AuthMethod holds the configuration for the Vault auth method login.
	AuthMethod *structs.VaultAuthMethod
	// LoginPath is optional. It sets the API path of the login request of the client.
	// If it is empty, the client gets the path from AuthMethod.MountPath.
	LoginPath string
	// LoginDataGen makes the parameter map with the data of the login API request.
	// Some auth methods need it to change the AuthMethod.Params into the login data
	// of the API request.
	LoginDataGen LoginDataGeneratorFn
}

// NewVaultAPIAuthClient creates a VaultAuthClient that uses the Vault API to perform a login.
func NewVaultAPIAuthClient(authMethod *structs.VaultAuthMethod, loginPath string) *VaultAuthClient {
	if loginPath == "" {
		loginPath = fmt.Sprintf("auth/%s/login", authMethod.MountPath)
	}
	return &VaultAuthClient{
		AuthMethod: authMethod,
		LoginPath:  loginPath,
	}
}

// Login performs a Vault login operation and returns the associated Vault token.
func (c *VaultAuthClient) Login(ctx context.Context, client *api.Client) (*api.Secret, error) { //nolint:contextcheck // A caller without a context gets the background context.
	var err error
	loginData := c.AuthMethod.Params

	// If there is a login data generator, use it to change the auth method params
	// into the login data of the API request.
	if c.LoginDataGen != nil {
		loginData, err = c.LoginDataGen(c.AuthMethod)
		if err != nil {
			return nil, fmt.Errorf("aws auth failed to generate login data: %w", err)
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}
	return client.Logical().WriteWithContext(ctx, c.LoginPath, loginData)
}

func toMapStringString(in map[string]interface{}) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if s, ok := v.(string); ok {
			out[k] = s
		} else {
			return nil, fmt.Errorf("invalid type for field %s: expected a string but got %T", k, v)
		}
	}
	return out, nil
}

// legacyCheck tells if the config Parameters field of the auth method has all
// the parameters that /login needs.
// Note: it returns true if it finds one or more /login fields (not all). The
// AWS client can call /login in more than one way, with different
// parameters.
func legacyCheck(params map[string]any, expectedKeys ...string) bool {
	for _, key := range expectedKeys {
		if v, ok := params[key]; ok && v != "" {
			return true
		}
	}
	return false
}

// stringParam returns the string value of a parameter of an auth method, or an
// error if the value is not a string.
func stringParam(params map[string]any, key string) (string, error) {
	v, ok := params[key].(string)
	if !ok {
		return "", fmt.Errorf("missing '%s' value", key)
	}
	return v, nil
}

// paramRole and paramJWT are the parameter names and the login request fields
// that more than one auth method uses.
const (
	paramRole = "role"
	paramJWT  = "jwt"
)
