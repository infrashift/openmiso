// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// bootstrapValidateSkip lists the golden bootstraps that the real Envoy
// rejects because of the test input only.
var bootstrapValidateSkip = map[string]string{
	"access-log-path":            "the access log path of the test does not exist",
	"access-logs-enabled-custom": "the access log path of the test is not writable",
	"custom-bootstrap":           "the custom bootstrap of the test has a field that Envoy does not know",
	"extra_-multiple":            "the extra listeners of the test have no address",
	"extra_-single":              "the extra listener of the test has no address",
	"stats-config-override":      "the stats config of the test has a field that Envoy does not know",
	"zipkin-tracing-config":      "the tracing config of the test uses the old v2 form",
}

// TestBootstrapGoldenEnvoyValidate runs `envoy --mode validate` on each
// bootstrap golden file. The test runs only when an `envoy` binary is on the
// PATH.
func TestBootstrapGoldenEnvoyValidate(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	envoy, err := exec.LookPath("envoy")
	if err != nil {
		t.Skip("no envoy binary on the PATH")
	}

	files, err := filepath.Glob(filepath.Join("testdata", "*.golden"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".golden")
		t.Run(name, func(t *testing.T) {
			if reason, ok := bootstrapValidateSkip[name]; ok {
				t.Skip(reason)
			}
			t.Parallel()
			out, err := exec.CommandContext(t.Context(), envoy, "--mode", "validate", "-c", f, //nolint:gosec // G204: the test finds the Envoy binary on the PATH.
				"-l", "error", "--disable-hot-restart").CombinedOutput()
			require.NoError(t, err, "envoy rejects the bootstrap:\n%s", out)
		})
	}
}
