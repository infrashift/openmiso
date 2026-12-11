// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discoverychain

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestHTTPRouteFiltersToDestinationPrefixRewrite checks that an empty path
// removes the prefix, and that no rewrite keeps the path.
func TestHTTPRouteFiltersToDestinationPrefixRewrite(t *testing.T) {
	t.Parallel()

	require.Equal(t, "", httpRouteFiltersToDestinationPrefixRewrite(nil))
	require.Equal(t, "/", httpRouteFiltersToDestinationPrefixRewrite(&structs.URLRewrite{Path: ""}))
	require.Equal(t, "/api", httpRouteFiltersToDestinationPrefixRewrite(&structs.URLRewrite{Path: "/api"}))
}
