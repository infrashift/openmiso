// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
)

func TestConfigCommand_noTabs(t *testing.T) {
	t.Parallel()
	require.NotContains(t, New().Help(), "\t")
}

// TestKindSpecificWriteWarning makes sure that each warning names the miso
// command and that zero values give no warning.
func TestKindSpecificWriteWarning(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		entry api.ConfigEntry
		want  string
	}{
		"service permissive": {
			entry: &api.ServiceConfigEntry{MutualTLSMode: api.MutualTLSModePermissive},
			want:  WarningServiceDefaultsPermissiveMTLS,
		},
		"service zero": {entry: &api.ServiceConfigEntry{}},
		"proxy permissive": {
			entry: &api.ProxyConfigEntry{MutualTLSMode: api.MutualTLSModePermissive},
			want:  WarningProxyDefaultsPermissiveMTLS,
		},
		"proxy zero": {entry: &api.ProxyConfigEntry{}},
		"mesh allow": {
			entry: &api.MeshConfigEntry{AllowEnablingPermissiveMutualTLS: true},
			want:  WarningMeshAllowEnablingPermissiveMutualTLS,
		},
		"mesh zero": {entry: &api.MeshConfigEntry{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, KindSpecificWriteWarning(tc.entry))
		})
	}

	for _, w := range []string{WarningProxyDefaultsPermissiveMTLS, WarningMeshAllowEnablingPermissiveMutualTLS} {
		require.Contains(t, w, "run `miso config list")
		require.NotContains(t, strings.ToLower(w), "consul")
	}
}
