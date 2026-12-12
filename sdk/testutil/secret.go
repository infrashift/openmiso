// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// SecretFile writes the secret to a new file and returns the path of the
// file. The agent configuration gives a secret only as the path of a file
// (ADR-0008). The test framework removes the file when the test ends. If
// SecretFile cannot write the file, it calls t.Fatal.
func SecretFile(t testing.TB, secret string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		t.Fatalf("err: %s", err)
	}
	return path
}
