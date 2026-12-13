// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/infrashift/openmiso/agent/structs"
)

// NewAppRoleAuthClient makes the client of the Vault AppRole auth method.
//
// It omits 2 config options, because it uses the auth config of the vault
// agent again:
//   - remove_secret_id_file_after_reading: do not remove a file that we do not
//     own.
//   - secret_id_response_wrapping_path: it wraps the secret before it goes to
//     disk. We do not need that.
func NewAppRoleAuthClient(authMethod *structs.VaultAuthMethod) (*VaultAuthClient, error) {
	authClient := NewVaultAPIAuthClient(authMethod, "")
	// check for hardcoded /login params
	if legacyCheck(authMethod.Params, "role_id", "secret_id") {
		return authClient, nil
	}

	// check for required config params
	key := "role_id_file_path"
	if val, ok := authMethod.Params[key].(string); !ok {
		return nil, fmt.Errorf("missing '%s' value", key)
	} else if strings.TrimSpace(val) == "" {
		return nil, fmt.Errorf("'%s' value is empty", key)
	}
	authClient.LoginDataGen = ArLoginDataGen

	return authClient, nil
}

// ArLoginDataGen reads the AppRole role ID and the optional secret ID from
// their files.
func ArLoginDataGen(authMethod *structs.VaultAuthMethod) (map[string]any, error) {
	// No check for legacy params is necessary. Only the other case uses this function.
	params := authMethod.Params
	// role_id is necessary
	roleIDFilePath, err := stringParam(params, "role_id_file_path")
	if err != nil {
		return nil, err
	}
	// secret_id is optional
	secretIDFilePath, hasSecret := params["secret_id_file_path"].(string)
	if hasSecret && strings.TrimSpace(secretIDFilePath) == "" {
		hasSecret = false
	}

	var rawRoleID, rawSecretID []byte
	data := make(map[string]any)
	if rawRoleID, err = os.ReadFile(roleIDFilePath); err != nil { //nolint:gosec // G304: the operator gives the path in the auth method config.
		return nil, err
	}
	data["role_id"] = string(rawRoleID)
	if hasSecret {
		switch rawSecretID, err = os.ReadFile(secretIDFilePath); { //nolint:gosec // G304: the operator gives the path in the auth method config.
		case err != nil:
			return nil, err
		case len(bytes.TrimSpace(rawSecretID)) > 0:
			data["secret_id"] = strings.TrimSpace(string(rawSecretID))
		}
	}

	return data, nil
}
