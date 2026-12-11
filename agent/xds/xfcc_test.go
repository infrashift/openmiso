// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/xds/testcommon"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func xfccTestIntention(t *testing.T, peer string) *structs.Intention {
	t.Helper()
	ixn := structs.TestIntention(t)
	ixn.SourceName = "web"
	ixn.DestinationName = "db"
	ixn.SourcePeer = peer
	ixn.Action = structs.IntentionActionAllow
	//nolint:staticcheck // the RBAC tests need the precedence of each intention
	ixn.UpdatePrecedence()
	return ixn
}

func TestExpectPeeredXFCC(t *testing.T) {
	t.Parallel()

	bundles := proxycfg.TestPeerTrustBundles(t).Bundles
	local := structs.SimplifiedIntentions{xfccTestIntention(t, "")}
	peered := structs.SimplifiedIntentions{xfccTestIntention(t, ""), xfccTestIntention(t, "peer-a")}

	require.False(t, expectPeeredXFCC(local, true, bundles))
	require.False(t, expectPeeredXFCC(peered, false, bundles))
	require.False(t, expectPeeredXFCC(peered, true, nil))
	require.True(t, expectPeeredXFCC(peered, true, bundles))
}

// httpConnectionManagerOf returns the HTTP connection manager of the first
// filter chain of a listener that has one.
func httpConnectionManagerOf(t *testing.T, l *envoy_listener_v3.Listener) *envoy_http_v3.HttpConnectionManager {
	t.Helper()
	for _, chain := range l.FilterChains {
		for _, filter := range chain.Filters {
			if filter.Name != httpConnectionManagerNewName {
				continue
			}
			tc, ok := filter.ConfigType.(*envoy_listener_v3.Filter_TypedConfig)
			require.True(t, ok)
			var hcm envoy_http_v3.HttpConnectionManager
			require.NoError(t, tc.TypedConfig.UnmarshalTo(&hcm))
			return &hcm
		}
	}
	require.FailNow(t, "the listener has no HTTP connection manager")
	return nil
}

func inboundHTTPSnapshot(t *testing.T) *proxycfg.ConfigSnapshot {
	t.Helper()
	snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
		ns.Proxy.Config["protocol"] = "http"
	}, nil)
	testcommon.SetupTLSRootsAndLeaf(t, snap)
	return snap
}

// TestInboundListener_XFCC checks that the local service does not get an
// XFCC element that the client sent.
func TestInboundListener_XFCC(t *testing.T) {
	t.Parallel()

	g := NewResourceGenerator(testutil.Logger(t), nil, false)

	t.Run("local intentions use SANITIZE_SET", func(t *testing.T) {
		snap := inboundHTTPSnapshot(t)
		snap.ConnectProxy.Intentions = structs.SimplifiedIntentions{xfccTestIntention(t, "")}

		msg, err := g.makeInboundListener(snap, xdscommon.PublicListenerName)
		require.NoError(t, err)
		l, ok := msg.(*envoy_listener_v3.Listener)
		require.True(t, ok)

		hcm := httpConnectionManagerOf(t, l)
		require.Equal(t, envoy_http_v3.HttpConnectionManager_SANITIZE_SET, hcm.ForwardClientCertDetails)
		require.Empty(t, hcm.GetRouteConfig().VirtualHosts[0].Routes[0].RequestHeadersToRemove)
	})

	t.Run("peered L7 intentions remove the header for the service", func(t *testing.T) {
		snap := inboundHTTPSnapshot(t)
		snap.ConnectProxy.Intentions = structs.SimplifiedIntentions{xfccTestIntention(t, "peer-a")}
		snap.ConnectProxy.InboundPeerTrustBundles = proxycfg.TestPeerTrustBundles(t).Bundles

		msg, err := g.makeInboundListener(snap, xdscommon.PublicListenerName)
		require.NoError(t, err)
		l, ok := msg.(*envoy_listener_v3.Listener)
		require.True(t, ok)

		hcm := httpConnectionManagerOf(t, l)
		require.Equal(t, envoy_http_v3.HttpConnectionManager_APPEND_FORWARD, hcm.ForwardClientCertDetails)
		route := hcm.GetRouteConfig().VirtualHosts[0].Routes[0]
		require.Equal(t, []string{xfccHeader}, route.RequestHeadersToRemove)
	})

	t.Run("gRPC with peered L7 intentions keeps the gateway element", func(t *testing.T) {
		snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
			ns.Proxy.Config["protocol"] = "grpc"
		}, nil)
		testcommon.SetupTLSRootsAndLeaf(t, snap)
		snap.ConnectProxy.Intentions = structs.SimplifiedIntentions{xfccTestIntention(t, "peer-a")}
		snap.ConnectProxy.InboundPeerTrustBundles = proxycfg.TestPeerTrustBundles(t).Bundles

		msg, err := g.makeInboundListener(snap, xdscommon.PublicListenerName)
		require.NoError(t, err)
		l, ok := msg.(*envoy_listener_v3.Listener)
		require.True(t, ok)

		hcm := httpConnectionManagerOf(t, l)
		require.Equal(t, envoy_http_v3.HttpConnectionManager_APPEND_FORWARD, hcm.ForwardClientCertDetails)
		route := hcm.GetRouteConfig().VirtualHosts[0].Routes[0]
		require.Equal(t, []string{xfccHeader}, route.RequestHeadersToRemove)
	})

	t.Run("sanitize setting removes the header", func(t *testing.T) {
		snap := inboundHTTPSnapshot(t)
		snap.ConnectProxy.MeshConfig = &structs.MeshConfigEntry{
			HTTP: &structs.MeshHTTPConfig{SanitizeXForwardedClientCert: true},
		}

		msg, err := g.makeInboundListener(snap, xdscommon.PublicListenerName)
		require.NoError(t, err)
		l, ok := msg.(*envoy_listener_v3.Listener)
		require.True(t, ok)

		hcm := httpConnectionManagerOf(t, l)
		require.Equal(t, envoy_http_v3.HttpConnectionManager_SANITIZE, hcm.ForwardClientCertDetails)
	})
}

// TestTerminatingGatewayRoutes_XFCC checks the routes of an HTTP service of a
// terminating gateway with peered L7 intentions.
func TestTerminatingGatewayRoutes_XFCC(t *testing.T) {
	t.Parallel()

	snap := proxycfg.TestConfigSnapshotTerminatingGateway(t, true, nil, nil)
	svc := structs.NewServiceName("web", nil)
	cfg := snap.TerminatingGateway.ServiceConfigs[svc]
	require.NotNil(t, cfg)
	cfg.ProxyConfig = map[string]interface{}{"protocol": "http"}
	snap.TerminatingGateway.ServiceConfigs[svc] = cfg

	g := NewResourceGenerator(testutil.Logger(t), nil, false)
	removes := func() []string {
		t.Helper()
		routes, err := g.routesForTerminatingGateway(snap)
		require.NoError(t, err)
		for _, msg := range routes {
			rc, ok := msg.(*envoy_route_v3.RouteConfiguration)
			require.True(t, ok)
			if rc.Name == connectServiceSNIForTest(snap, svc) {
				return rc.RequestHeadersToRemove
			}
		}
		require.FailNow(t, "no route for the service")
		return nil
	}

	require.Empty(t, removes())
	require.False(t, terminatingGatewayRemovesXFCC(snap, svc))

	if snap.TerminatingGateway.InboundPeerTrustBundles == nil {
		snap.TerminatingGateway.InboundPeerTrustBundles = map[structs.ServiceName][]*pbpeering.PeeringTrustBundle{}
	}
	snap.TerminatingGateway.Intentions[svc] = structs.SimplifiedIntentions{xfccTestIntention(t, "peer-a")}
	snap.TerminatingGateway.InboundPeerTrustBundles[svc] = proxycfg.TestPeerTrustBundles(t).Bundles
	require.True(t, terminatingGatewayRemovesXFCC(snap, svc))
	require.Equal(t, []string{xfccHeader}, removes())

	snap.TerminatingGateway.MeshConfig = &structs.MeshConfigEntry{
		HTTP: &structs.MeshHTTPConfig{SanitizeXForwardedClientCert: true},
	}
	require.False(t, terminatingGatewayRemovesXFCC(snap, svc))
}

func connectServiceSNIForTest(snap *proxycfg.ConfigSnapshot, svc structs.ServiceName) string {
	return connect.ServiceSNI(svc.Name, "", svc.NamespaceOrDefault(), svc.PartitionOrDefault(),
		snap.Datacenter, snap.Roots.TrustDomain)
}
