// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
	"google.golang.org/protobuf/proto"
)

// xfccHeader is the name of the header that has the client certificate data.
const xfccHeader = "x-forwarded-client-cert"

// expectPeeredXFCC tells if the RBAC rules of an HTTP listener read the
// identity of a peered source from the XFCC header. A local mesh gateway sets
// this header element for a request from a peered cluster.
func expectPeeredXFCC(
	intentions structs.SimplifiedIntentions,
	isHTTP bool,
	peerTrustBundles []*pbpeering.PeeringTrustBundle,
) bool {
	if !isHTTP || len(peerTrustBundles) == 0 {
		return false
	}
	for _, ixn := range intentions {
		assert.That(ixn != nil, "an intention must not be nil")
		if ixn.SourcePeer != "" {
			return true
		}
	}
	return false
}

// setInboundXFCC sets how an inbound HTTP listener treats the XFCC header.
//
// A client can send an XFCC header with a false identity. The listener must
// not send the elements of the client to the local service:
//
//   - Without peered L7 intentions, the listener uses SANITIZE_SET. The local
//     service gets one element, for the connection of the client.
//   - With peered L7 intentions, the RBAC rules must read the element from
//     the local mesh gateway, so the listener uses APPEND_FORWARD, and the
//     route removes the header before it sends the request to the local
//     service.
func setInboundXFCC(opts *listenerFilterOpts, peered bool) {
	assert.That(opts != nil, "the listener filter options must not be nil")

	// With RDS, the route configuration removes the header. See
	// removeXFCCFromRoutes.
	opts.forwardClientDetails = true
	if !peered {
		opts.forwardClientPolicy = envoy_http_v3.HttpConnectionManager_SANITIZE_SET
		opts.removeXFCCForApp = false
		return
	}
	opts.forwardClientPolicy = envoy_http_v3.HttpConnectionManager_APPEND_FORWARD
	opts.removeXFCCForApp = true
	assert.That(opts.forwardClientDetails, "the listener forwards the client details")
}

// terminatingGatewayRemovesXFCC tells if the routes of a service of a
// terminating gateway must remove the XFCC header. It uses the same rule as
// the listener of the service (setInboundXFCC).
func terminatingGatewayRemovesXFCC(cfgSnap *proxycfg.ConfigSnapshot, svc structs.ServiceName) bool {
	assert.That(cfgSnap != nil, "the config snapshot must not be nil")
	assert.That(svc.Name != "", "the service name must be set")

	mesh := cfgSnap.MeshConfig()
	if mesh != nil && mesh.HTTP != nil && mesh.HTTP.SanitizeXForwardedClientCert {
		// The listener uses SANITIZE. The header does not get to the service.
		return false
	}
	return expectPeeredXFCC(
		cfgSnap.TerminatingGateway.Intentions[svc],
		true,
		cfgSnap.TerminatingGateway.InboundPeerTrustBundles[svc],
	)
}

// removeXFCCFromRoutes makes each route configuration remove the XFCC header
// before the request goes to the service.
func removeXFCCFromRoutes(resources []proto.Message) {
	for _, resource := range resources {
		route, ok := resource.(*envoy_route_v3.RouteConfiguration)
		assert.That(ok, "a route resource must be a route configuration")
		route.RequestHeadersToRemove = append(route.RequestHeadersToRemove, xfccHeader)
		assert.That(len(route.RequestHeadersToRemove) > 0, "the route removes the XFCC header")
	}
}
