// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package debug

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAgentServesPprof checks that the command captures pprof from an agent
// with ACLs, also when enable_debug is false. The agent then checks the token
// for operator:read.
func TestAgentServesPprof(t *testing.T) {
	t.Parallel()

	cases := []struct {
		enableDebug, aclsEnabled, want bool
	}{
		{false, false, false},
		{true, false, true},
		{false, true, true},
		{true, true, true},
	}
	for _, tc := range cases {
		got, err := agentServesPprof(map[string]interface{}{
			"EnableDebug": tc.enableDebug,
			"ACLsEnabled": tc.aclsEnabled,
		})
		require.NoError(t, err)
		require.Equal(t, tc.want, got, "enable_debug=%v acls=%v", tc.enableDebug, tc.aclsEnabled)
	}

	_, err := agentServesPprof(map[string]interface{}{"EnableDebug": true})
	require.Error(t, err)
}
