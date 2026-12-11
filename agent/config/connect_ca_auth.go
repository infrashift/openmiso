// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"fmt"
	"path/filepath"

	"github.com/infrashift/openmiso/agent/connect/ca"
)

// connectCAAuthFileDirs returns connect.ca_auth_file_dirs as clean paths. When
// the setting is not set, it returns the default directories of the Vault
// provider. An empty list means that no auth method can read a file.
func connectCAAuthFileDirs(dirs []string) []string {
	if dirs == nil {
		return ca.DefaultCAAuthFileDirs()
	}
	clean := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		clean = append(clean, filepath.Clean(dir))
	}
	return clean
}

// validateConnectCAAuthFileDirs checks that each directory has an absolute
// path.
func validateConnectCAAuthFileDirs(dirs []string) error {
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("connect.ca_auth_file_dirs: %q must be an absolute path", dir)
		}
	}
	return nil
}
