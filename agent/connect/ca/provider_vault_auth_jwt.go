// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"fmt"
	"os"
	"strings"

	"github.com/infrashift/openmiso/agent/structs"
)

// NewJwtAuthClient makes the client of the Vault JWT auth method.
func NewJwtAuthClient(authMethod *structs.VaultAuthMethod) (*VaultAuthClient, error) {
	params := authMethod.Params

	role, ok := params[paramRole].(string)
	if !ok || strings.TrimSpace(role) == "" {
		return nil, fmt.Errorf("missing 'role' value")
	}

	authClient := NewVaultAPIAuthClient(authMethod, "")
	if legacyCheck(params, paramJWT) {
		return authClient, nil
	}

	// The auto-auth config needs the path. But it seems that the callers of this
	// auth provider give the jwt token directly. So the token file path is
	// necessary only if there is no token string.
	tokenPath, ok := params["path"].(string)
	if !ok || strings.TrimSpace(tokenPath) == "" {
		return nil, fmt.Errorf("missing 'path' value")
	}
	authClient.LoginDataGen = JwtLoginDataGen
	return authClient, nil
}

// JwtLoginDataGen reads the JWT from its file.
func JwtLoginDataGen(authMethod *structs.VaultAuthMethod) (map[string]any, error) {
	params := authMethod.Params
	role, err := stringParam(params, paramRole)
	if err != nil {
		return nil, err
	}
	tokenPath, err := stringParam(params, "path")
	if err != nil {
		return nil, err
	}
	rawToken, err := os.ReadFile(tokenPath) //nolint:gosec // G304: the operator gives the path in the auth method config.
	if err != nil {
		return nil, err
	}

	return map[string]any{
		paramRole: role,
		paramJWT:  strings.TrimSpace(string(rawToken)),
	}, nil
}
