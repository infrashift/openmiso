// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestUpstreamID_Namespace checks that an upstream ID keeps its namespace
// in its string form and in its Envoy ID (ADR-0024). Two upstreams with the
// same name in two namespaces must not share a cache key or an Envoy name.
func TestUpstreamID_Namespace(t *testing.T) {
	t.Parallel()
	inDefault := NewUpstreamID(&structs.Upstream{DestinationName: "db"})
	inTeamA := NewUpstreamID(&structs.Upstream{DestinationName: "db", DestinationNamespace: "team-a", Datacenter: "dc2"})

	require.Equal(t, "db", inDefault.String())
	require.Equal(t, "team-a/db?dc=dc2", inTeamA.String())
	require.Equal(t, inTeamA, UpstreamIDFromString(inTeamA.String()))
	require.Equal(t, inDefault, UpstreamIDFromString(inDefault.String()))

	require.Equal(t, "db", inDefault.EnvoyID())
	require.Equal(t, "team-a/db?dc=dc2", inTeamA.EnvoyID())
	sameName := NewUpstreamID(&structs.Upstream{DestinationName: "db", DestinationNamespace: "team-a"})
	require.NotEqual(t, inDefault.EnvoyID(), sameName.EnvoyID())

	query := NewUpstreamID(&structs.Upstream{DestinationType: structs.UpstreamDestTypePreparedQuery, DestinationName: "q"})
	require.Equal(t, query, UpstreamIDFromString(query.String()))
}
