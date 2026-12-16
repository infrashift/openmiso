// SPDX-License-Identifier: MPL-2.0

package config

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoad_ReadReplica(t *testing.T) {
	load := func(devMode bool, settings string) (LoadResult, error) {
		source := fmt.Sprintf("data_dir: %q\nbind_addr: \"127.0.0.1\"\n%s\n", t.TempDir(), settings)
		return Load(LoadOpts{DevMode: &devMode, CUE: []string{source}})
	}
	for _, settings := range []string{
		"server: true, read_replica: true", "server: true, non_voting_server: true", "server: true, bootstrap_expect: 3, read_replica: true",
	} {
		result, err := load(false, settings)
		require.NoError(t, err, settings)
		require.True(t, result.RuntimeConfig.ReadReplica, settings)
		for _, warning := range result.Warnings {
			require.NotContains(t, warning, "read_replica", settings)
		}
	}
	for settings, want := range map[string]string{
		"server: false, read_replica: true":                     "only a server",
		"server: true, bootstrap: true, read_replica: true":     "cannot bootstrap",
		"server: true, bootstrap_expect: 1, read_replica: true": "cannot bootstrap",
	} {
		_, err := load(false, settings)
		require.ErrorContains(t, err, want, settings)
	}
	_, err := load(true, "read_replica: true")
	require.ErrorContains(t, err, "dev mode")
}
