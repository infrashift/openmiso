// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package create

import (
	"crypto"
	"crypto/x509"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestValidateCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(nil).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestCACreateCommand(t *testing.T) {
	testDir := testutil.TempDir(t, "ca-create")

	t.Chdir(testDir)

	type testcase struct {
		name       string
		args       []string
		caPath     string
		keyPath    string
		extraCheck func(t *testing.T, cert *x509.Certificate)
	}
	// These subtests must run one after the other.
	cases := []testcase{
		{
			"ca defaults",
			nil,
			"miso-agent-ca.pem",
			"miso-agent-ca-key.pem",
			func(t *testing.T, cert *x509.Certificate) {
				require.Equal(t, 1825*24*time.Hour, time.Until(cert.NotAfter).Round(24*time.Hour))
				require.False(t, cert.PermittedDNSDomainsCritical)
				require.Len(t, cert.PermittedDNSDomains, 0)
			},
		},
		{
			"ca options",
			[]string{
				"-days=365",
				"-name-constraint=true",
				"-domain=foo",
				"-additional-name-constraint=bar",
			},
			"foo-agent-ca.pem",
			"foo-agent-ca-key.pem",
			func(t *testing.T, cert *x509.Certificate) {
				require.Equal(t, 365*24*time.Hour, time.Until(cert.NotAfter).Round(24*time.Hour))
				require.True(t, cert.PermittedDNSDomainsCritical)
				require.Len(t, cert.PermittedDNSDomains, 3)
				require.ElementsMatch(t, cert.PermittedDNSDomains, []string{"foo", "localhost", "bar"})
			},
		},
		{
			"with cluster-id",
			[]string{
				"-domain=foo",
				"-cluster-id=uuid",
			},
			"foo-agent-ca.pem",
			"foo-agent-ca-key.pem",
			func(t *testing.T, cert *x509.Certificate) {
				require.Len(t, cert.URIs, 1)
				require.Equal(t, cert.URIs[0].String(), "spiffe://uuid.foo")
			},
		},
		{
			"with common-name",
			[]string{
				"-common-name=foo",
			},
			"miso-agent-ca.pem",
			"miso-agent-ca-key.pem",
			func(t *testing.T, cert *x509.Certificate) {
				require.Equal(t, cert.Subject.CommonName, "foo")
			},
		},
		{
			"without common-name",
			[]string{},
			"miso-agent-ca.pem",
			"miso-agent-ca-key.pem",
			func(t *testing.T, cert *x509.Certificate) {
				require.True(t, strings.HasPrefix(cert.Subject.CommonName, "OpenMiso Agent CA"))
			},
		},
	}
	for _, tc := range cases {
		require.True(t, t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			cmd := New(ui)
			require.Equal(t, 0, cmd.Run(tc.args), ui.ErrorWriter.String())
			require.Equal(t, "", ui.ErrorWriter.String())

			cert, _ := expectFiles(t, tc.caPath, tc.keyPath)
			require.True(t, cert.BasicConstraintsValid)
			require.Equal(t, x509.KeyUsageCertSign|x509.KeyUsageCRLSign|x509.KeyUsageDigitalSignature, cert.KeyUsage)
			require.True(t, cert.IsCA)
			require.Equal(t, cert.AuthorityKeyId, cert.SubjectKeyId)
			tc.extraCheck(t, cert)
			require.NoError(t, os.Remove(tc.caPath))
			require.NoError(t, os.Remove(tc.keyPath))
		}))
	}
}

func expectFiles(t *testing.T, caPath, keyPath string) (*x509.Certificate, crypto.Signer) {
	t.Helper()

	require.FileExists(t, caPath)
	require.FileExists(t, keyPath)

	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal("should not happen", err)
	}
	if want, have := fs.FileMode(0o600), fi.Mode().Perm(); want != have {
		t.Fatalf("private key file %s: permissions: want: %o; have: %o", keyPath, want, have)
	}

	caData, err := os.ReadFile(filepath.Clean(caPath))
	require.NoError(t, err)
	keyData, err := os.ReadFile(filepath.Clean(keyPath))
	require.NoError(t, err)

	ca, err := connect.ParseCert(string(caData))
	require.NoError(t, err)
	require.NotNil(t, ca)

	signer, err := connect.ParseSigner(string(keyData))
	require.NoError(t, err)
	require.NotNil(t, signer)

	return ca, signer
}

// TestCACreateCommand_KeepsSymlink makes sure that the command does not
// replace a symbolic link at the name of the key file. A symbolic link
// that points to no file is also a file that exists.
func TestCACreateCommand_KeepsSymlink(t *testing.T) {
	testDir := testutil.TempDir(t, "ca-create-symlink")
	t.Chdir(testDir)

	target := filepath.Join(testDir, "missing-target")
	require.NoError(t, os.Symlink(target, "miso-agent-ca-key.pem"))

	ui := cli.NewMockUi()
	require.Equal(t, 1, New(ui).Run(nil))
	require.Contains(t, ui.ErrorWriter.String(), "miso-agent-ca-key.pem already exists.")

	got, err := os.Readlink("miso-agent-ca-key.pem")
	require.NoError(t, err)
	require.Equal(t, target, got)
	require.NoFileExists(t, "miso-agent-ca.pem")
	require.NoFileExists(t, target)
}

// TestCACreateCommand_KeyMode makes sure that only the owner can read the
// key file, also when the umask lets other users read new files.
func TestCACreateCommand_KeyMode(t *testing.T) {
	testDir := testutil.TempDir(t, "ca-create-mode")
	t.Chdir(testDir)

	ui := cli.NewMockUi()
	require.Equal(t, 0, New(ui).Run(nil), ui.ErrorWriter.String())
	require.Equal(t, "==> Saved miso-agent-ca.pem\n==> Saved miso-agent-ca-key.pem\n", ui.OutputWriter.String())

	fi, err := os.Lstat("miso-agent-ca-key.pem")
	require.NoError(t, err)
	require.Zero(t, fi.Mode().Perm()&0o077, "mode %o", fi.Mode().Perm())
	require.True(t, fi.Mode().IsRegular())
}
