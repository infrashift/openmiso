// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// TestSynthesizeChains_BadRoute checks that a route that does not compile
// does not stop the other routes of the listener.
func TestSynthesizeChains_BadRoute(t *testing.T) {
	t.Parallel()

	listener := structs.APIGatewayListener{Name: "http", Protocol: structs.ListenerProtocolHTTP, Port: 8080}
	gw := &structs.APIGatewayConfigEntry{Kind: structs.APIGateway, Name: "gateway", Listeners: []structs.APIGatewayListener{listener}}
	good := &structs.HTTPRouteConfigEntry{
		Kind: structs.HTTPRoute, Name: "good",
		Rules: []structs.HTTPRouteRule{{Services: []structs.HTTPService{{Name: "web"}}}},
	}
	// Two services with weight 0 give a split with no service, and the
	// discovery chain does not compile.
	bad := &structs.HTTPRouteConfigEntry{
		Kind: structs.HTTPRoute, Name: "bad",
		Rules: []structs.HTTPRouteRule{{
			Matches:  []structs.HTTPMatch{{Path: structs.HTTPPathMatch{Match: structs.HTTPPathMatchPrefix, Value: "/bad"}}},
			Services: []structs.HTTPService{{Name: "a", Weight: 0}, {Name: "b", Weight: 0}},
		}},
	}

	snap := &configSnapshotAPIGateway{
		GatewayConfig: gw,
		HTTPRoutes:    watch.NewMap[structs.ResourceReference, *structs.HTTPRouteConfigEntry](),
		ConfigSnapshotUpstreams: ConfigSnapshotUpstreams{
			DiscoveryChain: make(map[UpstreamID]*structs.CompiledDiscoveryChain),
		},
	}
	var bound structs.BoundAPIGatewayListener
	for _, r := range []*structs.HTTPRouteConfigEntry{good, bad} {
		ref := structs.ResourceReference{Kind: structs.HTTPRoute, Name: r.Name}
		snap.HTTPRoutes.InitWatch(ref, nil)
		snap.HTTPRoutes.Set(ref, r)
		bound.Routes = append(bound.Routes, ref)
	}
	for _, svc := range []string{"web", "a", "b"} {
		id := NewUpstreamIDFromServiceName(structs.NewServiceName(svc, nil))
		snap.DiscoveryChain[id] = discoverychain.TestCompileConfigEntries(t, svc, "default", "default", "dc1",
			connect.TestClusterID+".miso", nil, nil)
	}

	services, upstreams, compiled, err := snap.synthesizeChains(logging.NewDiscard(), "dc1", &listener, bound)
	require.NoError(t, err)
	require.Len(t, services, 1)
	require.Len(t, upstreams, 1)
	require.Len(t, compiled, 1)
	var routed []string
	for _, n := range compiled[0].Nodes {
		for _, r := range n.Routes {
			routed = append(routed, r.NextNode)
		}
	}
	require.NotEmpty(t, routed)
	for _, next := range routed {
		require.NotContains(t, next, "-0", "the bad route must not be in the chain")
	}
}
