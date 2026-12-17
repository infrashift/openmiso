// SPDX-License-Identifier: MPL-2.0

package config

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLoad_RemovedAutopilotKeys checks that the agent refuses each autopilot
// setting that ADR-0033 removed, and that the error gives the key.
func TestLoad_RemovedAutopilotKeys(t *testing.T) {
	for key, value := range map[string]string{
		"redundancy_zone_tag":       `"zone"`,
		"upgrade_version_tag":       `"build"`,
		"disable_upgrade_migration": "true",
	} {
		source := fmt.Sprintf("data_dir: %q\nautopilot: %s: %s\n", t.TempDir(), key, value)
		_, err := Load(LoadOpts{CUE: []string{source}})
		require.ErrorContains(t, err, "invalid config key autopilot."+key, key)
	}
}
