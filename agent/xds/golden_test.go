// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// update lets the tests write the current output to the golden files.
var update = flag.Bool("update", false, "update golden files")

// goldenSimple reads or writes a golden file that is the same for all the
// Envoy versions.
func goldenSimple(t *testing.T, name, got string) string {
	return golden(t, name, "", "", got)
}

// goldenEnvoy is a special variant of golden() that silos each named test by
// each supported envoy version
func goldenEnvoy(t *testing.T, name, envoyVersion, latestEnvoyVersion, got string) string {
	t.Helper()

	require.NotEmpty(t, envoyVersion)

	// The function needs the name of the golden file for the requested Envoy
	// version and for the latest Envoy version. When the xDS output is the
	// same for the two versions, only the latest golden file stays.
	subname := goldenEnvoyVersionName(t, envoyVersion)

	latestSubname := "latest"
	if envoyVersion == latestEnvoyVersion {
		subname = "latest"
	}

	return golden(t, name, subname, latestSubname, got)
}

func goldenEnvoyVersionName(t *testing.T, envoyVersion string) string {
	t.Helper()

	require.NotEmpty(t, envoyVersion)

	// The version checks use the complete version. The golden file names do
	// not include the patch part.
	ver := version.Must(version.NewVersion(envoyVersion))
	segments := ver.Segments()
	require.Len(t, segments, 3)

	return fmt.Sprintf("envoy-%d-%d-x", segments[0], segments[1])
}

// golden reads the expected data from the golden file, and returns it as a
// string. In update mode, it also writes the golden file.
//
// The name of the golden file has two parts, "name" and "subname". For the
// xDS tests, "name" is the name of the test. The Envoy major version gives
// "subname".
//
// When the golden file of subname is absent, the function compares with the
// golden file of latestSubname, if the caller gives one.
//
// With the -update flag, the function writes the "got" argument to the golden
// file. When "got" is the same as the latest golden file, the function
// deletes the golden file of subname. Then the testdata directory has no
// copies.
func golden(t *testing.T, name, subname, latestSubname, got string) string {
	t.Helper()

	suffix := ".golden"
	if subname != "" {
		suffix = fmt.Sprintf(".%s.golden", subname)
	}

	golden := filepath.Join("testdata", name+suffix)

	var latestGoldenPath, latestExpected string
	isLatest := subname == latestSubname
	// Include latestSubname in the latest golden path if it exists.
	if latestSubname == "" {
		latestGoldenPath = filepath.Join("testdata", fmt.Sprintf("%s.golden", name))
	} else {
		latestGoldenPath = filepath.Join("testdata", fmt.Sprintf("%s.%s.golden", name, latestSubname))
	}

	if raw, err := os.ReadFile(latestGoldenPath); err == nil { //nolint:gosec // G304: the test makes the path from its own name.
		latestExpected = string(raw)
	}

	// Handle easy updates to the golden files in the agent/xds/testdata
	// directory.
	//
	// To trim down PRs, we only create per-version golden files if they differ
	// from the latest version.

	if *update && got != "" {
		var gotInterface, latestExpectedInterface interface{}
		require.NoError(t, json.Unmarshal([]byte(got), &gotInterface))
		if latestExpected != "" {
			require.NoError(t, json.Unmarshal([]byte(latestExpected), &latestExpectedInterface))
		}

		// Remove non-latest golden files if they are the same as the latest one.
		if !isLatest && assert.ObjectsAreEqualValues(gotInterface, latestExpectedInterface) {
			// In update mode, delete a golden file that is the same as the
			// golden file of the latest Envoy version.
			err := os.Remove(golden)
			if err != nil && !os.IsNotExist(err) {
				require.NoError(t, err)
			}
			return got
		}

		// The tests compare with require.JSONEq, and that function uses
		// ObjectsAreEqualValues. So write the golden file only when the JSON
		// values change.
		if !assert.ObjectsAreEqualValues(gotInterface, latestExpectedInterface) {
			require.NoError(t, os.WriteFile(golden, []byte(got), 0o600))
		}
		return got
	}

	expected, err := os.ReadFile(golden) //nolint:gosec // G304: the test makes the path from its own name.
	if latestExpected != "" && os.IsNotExist(err) {
		// In readonly mode if a specific golden file isn't found, we fallback
		// on the latest one.
		return latestExpected
	}
	require.NoError(t, err)
	return string(expected)
}

func protoToJSON(t *testing.T, pb proto.Message) string {
	t.Helper()
	m := protojson.MarshalOptions{
		Indent: "  ",
	}
	gotJSON, err := m.Marshal(pb)
	require.NoError(t, err)
	return string(gotJSON)
}
