// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dns

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

func TestDNS_Recursor_StrategyRandom(t *testing.T) {
	configuredRecursors := []string{"1.1.1.1", "8.8.4.4", "8.8.8.8"}
	recursorStrategy := RecursorStrategy("random")

	retry.RunWith(&retry.Counter{Count: 5}, t, func(r *retry.R) {
		recursorsToQuery := make([]string, 0, len(configuredRecursors))
		for _, idx := range recursorStrategy.Indexes(len(configuredRecursors)) {
			recursorsToQuery = append(recursorsToQuery, configuredRecursors[idx])
		}

		// Verify that the slices contain the same elements.
		require.ElementsMatch(r, configuredRecursors, recursorsToQuery)

		// Verify that the elements are not in the same order.
		require.NotEqual(r, configuredRecursors, recursorsToQuery)
	})
}

func TestDNS_Recursor_StrategySequential(t *testing.T) {
	expectedRecursors := []string{"1.1.1.1", "8.8.4.4", "8.8.8.8"}
	recursorStrategy := RecursorStrategy("sequential")

	recursorsToQuery := make([]string, 0, len(expectedRecursors))
	for _, idx := range recursorStrategy.Indexes(len(expectedRecursors)) {
		recursorsToQuery = append(recursorsToQuery, expectedRecursors[idx])
	}

	// The order of the recursors is the order of the configuration.
	require.Equal(t, recursorsToQuery, expectedRecursors)
}

func TestHasInvalidNameChar(t *testing.T) {
	cases := map[string]bool{
		"":         false,
		"web":      false,
		"Web-01":   false,
		"-":        false,
		"web_01":   true,
		"web 01":   true,
		"web.01":   true,
		"web\\01":  true, // The old character class let a backslash through.
		"w\u00e9b": true,
		"web\n":    true,
	}
	for name, want := range cases {
		require.Equal(t, want, HasInvalidNameChar(name), "%q", name)
	}
}
