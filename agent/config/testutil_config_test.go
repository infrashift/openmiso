// SPDX-License-Identifier: MPL-2.0

package config

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil"
)

// TestParse_TestServerConfig makes sure that the agent accepts the file that
// sdk/testutil writes. A nil list with no omitempty option becomes null in the
// file, and a null value is an error.
func TestParse_TestServerConfig(t *testing.T) {
	data, err := json.Marshal(&testutil.TestServerConfig{NodeName: "a"})
	require.NoError(t, err)
	parsed, err := FileSource{Name: "config.json", Format: "json", Data: string(data)}.Parse()
	require.NoError(t, err, string(data))
	require.Equal(t, "a", *parsed.NodeName)
}
