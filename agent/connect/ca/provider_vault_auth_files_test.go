// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

func writeAuthTestFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("secret"), 0o600))
}

func TestCheckVaultAuthFiles(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	allowed := filepath.Join(root, "allowed")
	outside := filepath.Join(root, "outside")
	writeAuthTestFile(t, filepath.Join(allowed, "token"))
	writeAuthTestFile(t, filepath.Join(outside, "secret"))

	// A Kubernetes token directory: "token" links to "..data/token", and
	// "..data" links to a directory with a time stamp in its name.
	k8sDir := filepath.Join(root, "k8s")
	writeAuthTestFile(t, filepath.Join(k8sDir, "..2026_12_10", "token"))
	require.NoError(t, os.Symlink("..2026_12_10", filepath.Join(k8sDir, "..data")))
	require.NoError(t, os.Symlink(filepath.Join("..data", "token"), filepath.Join(k8sDir, "token")))

	// A link in the allowed directory to a file outside of it.
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(allowed, "escape")))

	// A sibling directory whose name starts with the name of the allowed one.
	writeAuthTestFile(t, filepath.Join(root, "allowed-not", "token"))

	dirs := []string{allowed, k8sDir}
	k8s := func(path string) *structs.VaultAuthMethod {
		return &structs.VaultAuthMethod{
			Type:   VaultAuthMethodTypeKubernetes,
			Params: map[string]any{"role": "r", "token_path": path},
		}
	}

	cases := []struct {
		name    string
		method  *structs.VaultAuthMethod
		wantErr string
	}{
		{name: "file in an allowed directory", method: k8s(filepath.Join(allowed, "token"))},
		{name: "Kubernetes token links", method: k8s(filepath.Join(k8sDir, "token"))},
		{
			name:    "file outside the allowed directories",
			method:  k8s(filepath.Join(outside, "secret")),
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{
			name:    "link to a file outside",
			method:  k8s(filepath.Join(allowed, "escape")),
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{
			name:    "sibling directory with the same prefix",
			method:  k8s(filepath.Join(root, "allowed-not", "token")),
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{
			name:    "path with a parent element",
			method:  k8s(filepath.Join(allowed, "..", "outside", "secret")),
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{name: "relative path", method: k8s("token"), wantErr: "absolute path"},
		{
			name: "JWT path",
			method: &structs.VaultAuthMethod{
				Type:   VaultAuthMethodTypeJWT,
				Params: map[string]any{"role": "r", "path": filepath.Join(outside, "secret")},
			},
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{
			name: "AppRole secret ID path",
			method: &structs.VaultAuthMethod{
				Type: VaultAuthMethodTypeAppRole,
				Params: map[string]any{
					"role_id_file_path":   filepath.Join(allowed, "token"),
					"secret_id_file_path": filepath.Join(outside, "secret"),
				},
			},
			wantErr: "not in a directory of connect.ca_auth_file_dirs",
		},
		{
			name:   "auth method that reads no file",
			method: &structs.VaultAuthMethod{Type: VaultAuthMethodTypeAWS},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkVaultAuthFiles(tc.method, dirs)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestCheckVaultAuthFiles_NoDirectories(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "token")
	writeAuthTestFile(t, path)
	method := &structs.VaultAuthMethod{
		Type:   VaultAuthMethodTypeKubernetes,
		Params: map[string]any{"role": "r", "token_path": path},
	}
	require.ErrorContains(t, checkVaultAuthFiles(method, nil), "not in a directory")
}

// TestVaultLogin_ChecksAuthFiles checks that vaultLogin rejects the file
// before it reads it or contacts Vault (CVE-2026-2808).
func TestVaultLogin_ChecksAuthFiles(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "acl-tokens.json")
	writeAuthTestFile(t, path)
	method := &structs.VaultAuthMethod{
		Type:   VaultAuthMethodTypeKubernetes,
		Params: map[string]any{"role": "r", "token_path": path},
	}
	_, err := vaultLogin(t.Context(), nil, method, DefaultCAAuthFileDirs())
	require.ErrorContains(t, err, "not in a directory of connect.ca_auth_file_dirs")
}
