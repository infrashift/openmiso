// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// maxAuthFileDirs is the maximum number of directories in
// connect.ca_auth_file_dirs.
const maxAuthFileDirs = 64

// DefaultCAAuthFileDirs returns the directories that the Vault auth methods
// can read when connect.ca_auth_file_dirs is not set: the directory of the
// Kubernetes service account token.
func DefaultCAAuthFileDirs() []string {
	dirs := []string{
		"/var/run/secrets/kubernetes.io/serviceaccount",
		"/run/secrets/kubernetes.io/serviceaccount",
	}
	assert.That(len(dirs) <= maxAuthFileDirs, "the default directories are in the limit")
	return dirs
}

// vaultAuthFilePaths returns the files that an auth method reads at login.
func vaultAuthFilePaths(authMethod *structs.VaultAuthMethod) []string {
	assert.That(authMethod != nil, "the auth method must not be nil")
	param := func(key string) string {
		value, ok := authMethod.Params[key].(string)
		if !ok {
			return ""
		}
		return strings.TrimSpace(value)
	}

	var paths []string
	switch authMethod.Type {
	case VaultAuthMethodTypeKubernetes:
		path := param("token_path")
		if path == "" {
			path = defaultK8SServiceAccountTokenPath
		}
		paths = append(paths, path)
	case VaultAuthMethodTypeJWT:
		paths = append(paths, param("path"))
	case VaultAuthMethodTypeAppRole:
		paths = append(paths, param("role_id_file_path"), param("secret_id_file_path"))
	}

	result := paths[:0]
	for _, path := range paths {
		if path != "" {
			result = append(result, path)
		}
	}
	assert.That(len(result) <= 2, "an auth method reads at most two files")
	return result
}

// checkVaultAuthFiles checks that each file of the auth method is in one of
// the allowed directories.
//
// The CA configuration names the files, and a token with operator:write can
// change the CA configuration through the API. Without this check, the server
// read any file and sent its content to Vault (CVE-2026-2808). The allowed
// directories come from the agent configuration file, not from the API.
func checkVaultAuthFiles(authMethod *structs.VaultAuthMethod, allowedDirs []string) error {
	assert.That(authMethod != nil, "the auth method must not be nil")
	if len(allowedDirs) > maxAuthFileDirs {
		return fmt.Errorf("connect.ca_auth_file_dirs has more than %d directories", maxAuthFileDirs)
	}
	paths := vaultAuthFilePaths(authMethod)
	assert.That(len(paths) <= 2, "an auth method reads at most two files")
	for _, path := range paths {
		if err := checkAuthFile(path, allowedDirs); err != nil {
			return err
		}
	}
	return nil
}

// checkAuthFile checks one file. It follows each symbolic link first, so that
// a link in an allowed directory cannot point to a file in a different
// directory.
func checkAuthFile(path string, allowedDirs []string) error {
	assert.That(path != "", "the path must not be empty")
	if !filepath.IsAbs(path) {
		return fmt.Errorf("the Vault auth file %q must have an absolute path", path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("cannot resolve the Vault auth file %q: %w", path, err)
	}
	assert.That(filepath.IsAbs(resolved), "EvalSymlinks keeps an absolute path absolute")
	for _, dir := range allowedDirs {
		resolvedDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		if isInDir(resolved, resolvedDir) {
			return nil
		}
	}
	return fmt.Errorf("the Vault auth file %q is not in a directory of connect.ca_auth_file_dirs", path)
}

// isInDir returns true when path is below dir. Both paths must be clean and
// absolute. A Kubernetes token directory holds entries such as "..data", so
// the check compares path elements, not a string prefix.
func isInDir(path, dir string) bool {
	assert.That(filepath.IsAbs(path), "the caller gives an absolute path")
	rel, err := filepath.Rel(dir, path)
	assert.That(err != nil || rel != "", "filepath.Rel gives \".\" for the same path, never an empty path")
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
