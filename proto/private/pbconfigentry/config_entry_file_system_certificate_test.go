// SPDX-License-Identifier: MPL-2.0

package pbconfigentry

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestFileSystemCertificate_RoundTrip verifies that the stream from the servers
// to the agents keeps all the fields.
func TestFileSystemCertificate_RoundTrip(t *testing.T) {
	entry := &structs.FileSystemCertificateConfigEntry{
		Kind:           structs.FileSystemCertificate,
		Name:           "cert",
		Certificate:    "/certs/a.crt",
		PrivateKey:     "/certs/a.key",
		Meta:           map[string]string{"k": "v"},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInDefaultPartition(),
		RaftIndex:      structs.RaftIndex{CreateIndex: 3, ModifyIndex: 5},
	}
	got, ok := ConfigEntryToStructs(ConfigEntryFromStructs(entry)).(*structs.FileSystemCertificateConfigEntry)
	require.True(t, ok)
	entry.Kind = got.Kind // The stream gives the kind in its own field.
	require.Equal(t, entry, got)
}
