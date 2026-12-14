// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package tls

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New().Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

// TestWriteNewFile_DoesNotReplace makes sure that WriteNewFile does not
// change a file that exists.
func TestWriteNewFile_DoesNotReplace(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))

	require.ErrorIs(t, WriteNewFile(path, []byte("new"), KeyFileMode), os.ErrExist)

	got, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	require.Equal(t, "old", string(got))
}

// TestWriteNewFile_DoesNotFollowSymlink makes sure that WriteNewFile does
// not write through a symbolic link.
func TestWriteNewFile_DoesNotFollowSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "key.pem")
	require.NoError(t, os.Symlink(target, link))

	require.Error(t, WriteNewFile(link, []byte("secret"), KeyFileMode))
	require.NoFileExists(t, target)
	require.False(t, FileDoesNotExist(link))
}

// TestWriteNewFile_Mode makes sure that only the owner can read a key file.
func TestWriteNewFile_Mode(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "key.pem")
	require.True(t, FileDoesNotExist(path))

	require.NoError(t, WriteNewFile(path, []byte("secret"), KeyFileMode))

	fi, err := os.Stat(path)
	require.NoError(t, err)
	require.Zero(t, fi.Mode().Perm()&0o077, "mode %o", fi.Mode().Perm())
	require.False(t, FileDoesNotExist(path))
}

// TestWriteNewPair_RemovesCert makes sure that WriteNewPair removes the
// certificate file when it cannot write the key file.
func TestWriteNewPair_RemovesCert(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certFile := filepath.Join(dir, "ca.pem")
	keyFile := filepath.Join(dir, "ca-key.pem")
	require.NoError(t, os.WriteFile(keyFile, []byte("old"), 0o600))

	err := WriteNewPair(certFile, []byte("cert"), keyFile, []byte("key"))
	require.ErrorIs(t, err, os.ErrExist)
	require.NoFileExists(t, certFile)

	got, err := os.ReadFile(filepath.Clean(keyFile))
	require.NoError(t, err)
	require.Equal(t, "old", string(got))
}
