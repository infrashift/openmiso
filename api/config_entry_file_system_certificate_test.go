// SPDX-License-Identifier: MPL-2.0

package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAPI_ConfigEntries_FileSystemCertificate(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)
	configEntries := c.ConfigEntries()

	cert := &FileSystemCertificateConfigEntry{
		Kind:        FileSystemCertificate,
		Name:        "cert",
		Certificate: "/certs/a.crt",
		PrivateKey:  "/certs/a.key",
		Meta:        map[string]string{"foo": "bar"},
	}
	_, _, err := configEntries.Set(cert, nil)
	require.NoError(t, err)

	entry, _, err := configEntries.Get(FileSystemCertificate, "cert", nil)
	require.NoError(t, err)
	got, ok := entry.(*FileSystemCertificateConfigEntry)
	require.True(t, ok)
	require.Equal(t, cert.Certificate, got.Certificate)
	require.Equal(t, cert.PrivateKey, got.PrivateKey)
	require.Equal(t, cert.Meta, got.Meta)
	require.NotZero(t, got.ModifyIndex)

	entries, _, err := configEntries.List(FileSystemCertificate, nil)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	_, err = configEntries.Delete(FileSystemCertificate, "cert", nil)
	require.NoError(t, err)
	_, _, err = configEntries.Get(FileSystemCertificate, "cert", nil)
	require.ErrorContains(t, err, "404")
}
