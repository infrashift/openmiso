// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package version

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// update tells the tests to write the current output to the golden files.
var update = flag.Bool("update", false, "update golden files")

// golden returns the expected data of the golden file name. With -update, it
// first writes got to the golden file.
func golden(t *testing.T, name, got string) string {
	t.Helper()

	golden := filepath.Join("testdata", name+".golden")
	if *update && got != "" {
		err := os.WriteFile(golden, []byte(got), 0o600)
		require.NoError(t, err)
	}

	expected, err := os.ReadFile(golden) //nolint:gosec // G304: the test reads its own golden file.
	require.NoError(t, err)

	return string(expected)
}

func TestFormat(t *testing.T) {
	buildDate, err := time.Parse(time.RFC3339, "2022-06-01T13:18:45Z")
	require.NoError(t, err)
	info := Info{
		HumanVersion: "1.99.3-beta1",
		Version:      "1.99.3",
		Prerelease:   "beta1",
		Revision:     "5e5dbedd47a5f875b60e241c5555a9caab595246",
		BuildDate:    buildDate,
		RPC: RPCVersionInfo{
			Default: 2,
			Min:     1,
			Max:     3,
		},
	}

	formatters := map[string]Formatter{
		"pretty": newPrettyFormatter(),
		"json":   newJSONFormatter(),
	}

	for fmtName, formatter := range formatters {
		t.Run(fmtName, func(t *testing.T) {
			actual, err := formatter.Format(&info)
			require.NoError(t, err)

			expected := golden(t, fmtName, actual)
			require.Equal(t, expected, actual)
		})
	}
}
