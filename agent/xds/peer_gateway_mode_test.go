// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestPeerTargetGatewayMode(t *testing.T) {
	t.Parallel()

	local := &structs.DiscoveryTarget{Peer: "cluster-01", MeshGateway: structs.MeshGatewayConfig{Mode: structs.MeshGatewayModeLocal}}

	// A connect proxy uses the mode of its upstream.
	require.Equal(t, structs.MeshGatewayModeRemote,
		peerTargetGatewayMode(structs.ServiceKindConnectProxy, structs.MeshGatewayModeRemote, local))
	// A gateway has no upstream config, so it uses the mode of the target.
	for _, kind := range []structs.ServiceKind{structs.ServiceKindAPIGateway, structs.ServiceKindIngressGateway} {
		require.Equal(t, structs.MeshGatewayModeLocal,
			peerTargetGatewayMode(kind, structs.MeshGatewayModeDefault, local), kind)
	}
	require.Equal(t, structs.MeshGatewayModeDefault,
		peerTargetGatewayMode(structs.ServiceKindAPIGateway, structs.MeshGatewayModeDefault, nil))
}

// TestPeerLoadAssignment_APIGatewayLocalMode checks that an API gateway sends
// a peered target in local mode to its own local mesh gateways.
func TestPeerLoadAssignment_APIGatewayLocalMode(t *testing.T) {
	t.Parallel()

	snap := proxycfg.TestConfigSnapshotAPIGateway(t, "default", nil, nil, nil, nil, nil)
	key := snap.Locality.String()
	gateways := proxycfg.TestGatewayNodesDC1(t)
	snap.APIGateway.WatchedLocalGWEndpoints.InitWatch(key, nil)
	snap.APIGateway.WatchedLocalGWEndpoints.Set(key, gateways)

	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	uid := proxycfg.NewUpstreamIDFromTargetID(
		structs.NewDiscoveryTarget(structs.DiscoveryTargetOpts{Service: "db", Peer: "cluster-01"}).ID)
	la, err := g.makeUpstreamLoadAssignmentForPeerService(snap, "db-cluster", uid, structs.MeshGatewayModeLocal)
	require.NoError(t, err)
	require.NotNil(t, la, "the API gateway must use its local mesh gateways")
	require.Len(t, la.Endpoints, 1)
	require.Len(t, la.Endpoints[0].LbEndpoints, len(gateways))
}
