// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"os"
	"testing"
)

func TestSecretFile(t *testing.T) {
	a := SecretFile(t, "root")
	b := SecretFile(t, "towel")
	if a == b {
		t.Fatalf("two secrets have the same path %q", a)
	}
	data, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "root" {
		t.Fatalf("got %q, want %q", data, "root")
	}
	info, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("got mode %o, want 600", info.Mode().Perm())
	}
}
