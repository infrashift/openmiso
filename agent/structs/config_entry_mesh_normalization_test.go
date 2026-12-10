// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMeshConfigEntry_ValidateRequestNormalization(t *testing.T) {
	t.Parallel()

	entry := func(rn *RequestNormalizationMeshConfig) *MeshConfigEntry {
		return &MeshConfigEntry{HTTP: &MeshHTTPConfig{
			Incoming: &MeshDirectionalHTTPConfig{RequestNormalization: rn},
		}}
	}

	require.NoError(t, entry(nil).Validate())
	require.NoError(t, entry(&RequestNormalizationMeshConfig{}).Validate())
	require.NoError(t, entry(&RequestNormalizationMeshConfig{
		PathWithEscapedSlashesAction: PathWithEscapedSlashesUnescapeAndForward,
		HeadersWithUnderscoresAction: HeadersWithUnderscoresRejectRequest,
	}).Validate())

	err := entry(&RequestNormalizationMeshConfig{PathWithEscapedSlashesAction: "unescape"}).Validate()
	require.ErrorContains(t, err, "path_with_escaped_slashes_action")
	err = entry(&RequestNormalizationMeshConfig{HeadersWithUnderscoresAction: "IGNORE"}).Validate()
	require.ErrorContains(t, err, "headers_with_underscores_action")
}

func TestMeshConfigEntry_DeepCopyRequestNormalization(t *testing.T) {
	t.Parallel()

	orig := &MeshConfigEntry{HTTP: &MeshHTTPConfig{
		Incoming: &MeshDirectionalHTTPConfig{
			RequestNormalization: &RequestNormalizationMeshConfig{InsecureKeepRepeatedSlashes: true},
		},
	}}
	cp := orig.DeepCopy()
	cp.HTTP.Incoming.RequestNormalization.InsecureKeepRepeatedSlashes = false
	require.True(t, orig.HTTP.Incoming.RequestNormalization.InsecureKeepRepeatedSlashes)
}
