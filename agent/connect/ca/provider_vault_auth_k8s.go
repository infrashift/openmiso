// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"fmt"
	"os"
	"strings"

	"github.com/infrashift/openmiso/agent/structs"
)

// NewK8sAuthClient makes the client of the Vault Kubernetes auth method.
func NewK8sAuthClient(authMethod *structs.VaultAuthMethod) (*VaultAuthClient, error) {
	params := authMethod.Params
	role, ok := params[paramRole].(string)
	if !ok || strings.TrimSpace(role) == "" {
		return nil, fmt.Errorf("missing 'role' value")
	}
	// don't check for `token_path` as it is optional

	authClient := NewVaultAPIAuthClient(authMethod, "")
	// Note: the authMethod can give the `jwt` directly as a Param value. Params
	// is a freeform map in the config, so a user can hardcode it.
	if legacyCheck(params, paramJWT) {
		return authClient, nil
	}

	authClient.LoginDataGen = K8sLoginDataGen
	return authClient, nil
}

// K8sLoginDataGen reads the service account token from its file.
func K8sLoginDataGen(authMethod *structs.VaultAuthMethod) (map[string]any, error) {
	params := authMethod.Params
	role, err := stringParam(params, paramRole)
	if err != nil {
		return nil, err
	}

	// read token from file on path
	tokenPath, ok := params["token_path"].(string)
	if !ok || strings.TrimSpace(tokenPath) == "" {
		tokenPath = defaultK8SServiceAccountTokenPath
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
