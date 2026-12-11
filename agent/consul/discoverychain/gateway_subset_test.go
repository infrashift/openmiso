// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discoverychain

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestSynthesize_DefaultSubset checks that an API gateway route to a service
// uses the default subset of the service resolver, also when the service has
// a router.
func TestSynthesize_DefaultSubset(t *testing.T) {
	t.Parallel()

	compileWeb := func(withRouter bool) *structs.CompiledDiscoveryChain {
		set := configentry.NewDiscoveryChainSet()
		set.AddServices(&structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "web", Protocol: "http"})
		set.AddResolvers(&structs.ServiceResolverConfigEntry{
			Kind: structs.ServiceResolver, Name: "web", DefaultSubset: "v1",
			Subsets: map[string]structs.ServiceResolverSubset{
				"v1": {Filter: "Service.Meta.version == v1"},
				"v2": {Filter: "Service.Meta.version == v2"},
			},
		})
		if withRouter {
			set.AddRouters(&structs.ServiceRouterConfigEntry{
				Kind: structs.ServiceRouter, Name: "web",
				Routes: []structs.ServiceRoute{{
					Match:       &structs.ServiceRouteMatch{HTTP: &structs.ServiceRouteHTTPMatch{PathPrefix: "/v2"}},
					Destination: &structs.ServiceRouteDestination{ServiceSubset: "v2"},
				}},
			})
		}
		return TestCompileConfigEntries(t, "web", "default", "default", "dc1", "trustdomain.consul", nil, set)
	}

	for name, withRouter := range map[string]bool{"resolver only": false, "with router": true} {
		withRouter := withRouter
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			gw := &structs.APIGatewayConfigEntry{Kind: structs.APIGateway, Name: "gateway"}
			s := NewGatewayChainSynthesizer("dc1", "trustdomain.consul", "suffix", gw)
			s.AddHTTPRoute(structs.HTTPRouteConfigEntry{
				Kind:  structs.HTTPRoute,
				Name:  "route",
				Rules: []structs.HTTPRouteRule{{Services: []structs.HTTPService{{Name: "web"}}}},
			})
			_, compiled, err := s.Synthesize(compileWeb(withRouter))
			require.NoError(t, err)
			require.Len(t, compiled, 1)

			start := compiled[0].Nodes[compiled[0].StartNode]
			require.True(t, start.IsRouter())
			require.NotEmpty(t, start.Routes)
			for _, r := range start.Routes {
				require.Equal(t, "resolver:v1.web.default.default.dc1", r.NextNode)
			}
		})
	}
}
