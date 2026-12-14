// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/types"
)

// apiGatewayTLSSnapshot returns an API gateway with one listener, one inline
// certificate and the TLS settings of the listener.
func apiGatewayTLSSnapshot(t *testing.T, protocol structs.APIGatewayListenerProtocol, listenerTLS *structs.APIGatewayTLSConfiguration) *proxycfg.ConfigSnapshot {
	t.Helper()

	service := structs.NewServiceName("service", nil)
	serviceUID := proxycfg.NewUpstreamIDFromServiceName(service)
	serviceChain := discoverychain.TestCompileConfigEntries(t, "service", "default", "default", "dc1", connect.TestClusterID+".miso", nil, nil)
	certRef := structs.ResourceReference{Kind: structs.InlineCertificate, Name: "certificate"}
	parents := []structs.ResourceReference{{Kind: structs.APIGateway, Name: "api-gateway"}}

	var route structs.BoundRoute
	routeRef := structs.ResourceReference{Name: "route"}
	if protocol == structs.ListenerProtocolTCP {
		routeRef.Kind = structs.TCPRoute
		route = &structs.TCPRouteConfigEntry{
			Kind: structs.TCPRoute, Name: "route",
			Services: []structs.TCPService{{Name: "service"}},
			Parents:  parents,
		}
	} else {
		routeRef.Kind = structs.HTTPRoute
		route = &structs.HTTPRouteConfigEntry{
			Kind: structs.HTTPRoute, Name: "route",
			Rules:   []structs.HTTPRouteRule{{Services: []structs.HTTPService{{Name: "service"}}}},
			Parents: parents,
		}
	}

	tlsCfg := *listenerTLS
	tlsCfg.Certificates = []structs.ResourceReference{certRef}
	return proxycfg.TestConfigSnapshotAPIGateway(t, "default", nil,
		func(entry *structs.APIGatewayConfigEntry, bound *structs.BoundAPIGatewayConfigEntry) {
			entry.Listeners = []structs.APIGatewayListener{{
				Name: "listener", Protocol: protocol, Port: 8080, TLS: tlsCfg,
			}}
			bound.Listeners = []structs.BoundAPIGatewayListener{{
				Name:         "listener",
				Certificates: []structs.ResourceReference{certRef},
				Routes:       []structs.ResourceReference{routeRef},
			}}
		},
		[]structs.BoundRoute{route},
		[]structs.InlineCertificateConfigEntry{{
			Kind: structs.InlineCertificate, Name: "certificate",
			PrivateKey: gatewayTestPrivateKey, Certificate: gatewayTestCertificate,
		}},
		[]proxycfg.UpdateEvent{{
			CorrelationID: "discovery-chain:" + serviceUID.String(),
			Result:        &structs.DiscoveryChainResponse{Chain: serviceChain},
		}, {
			CorrelationID: "upstream-target:" + serviceChain.ID() + ":" + serviceUID.String(),
			Result:        &structs.IndexedCheckServiceNodes{Nodes: proxycfg.TestUpstreamNodes(t, "service")},
		}})
}

// tlsParamsOfChains returns the TLS parameters of each filter chain of the
// listeners.
func tlsParamsOfChains(t *testing.T, resources []proto.Message) []*envoy_tls_v3.TlsParameters {
	t.Helper()
	var params []*envoy_tls_v3.TlsParameters
	for _, msg := range resources {
		l, ok := msg.(*envoy_listener_v3.Listener)
		require.True(t, ok)
		for _, chain := range l.FilterChains {
			require.NotNil(t, chain.TransportSocket)
			var ctx envoy_tls_v3.DownstreamTlsContext
			require.NoError(t, chain.TransportSocket.GetTypedConfig().UnmarshalTo(&ctx))
			params = append(params, ctx.CommonTlsContext.TlsParams)
		}
	}
	return params
}

// TestAPIGatewayInlineCertificates_ListenerTLS checks that the filter chains of
// an inline certificate use the TLS versions and cipher suites of the listener.
func TestAPIGatewayInlineCertificates_ListenerTLS(t *testing.T) {
	t.Parallel()

	tlsCfg := structs.APIGatewayTLSConfiguration{
		MinVersion:   types.TLSv1_2,
		MaxVersion:   types.TLSv1_2,
		CipherSuites: []types.TLSCipherSuite{types.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	}
	want := makeTLSParametersFromTLSConfig(tlsCfg.MinVersion, tlsCfg.MaxVersion, tlsCfg.CipherSuites)

	for _, protocol := range []structs.APIGatewayListenerProtocol{structs.ListenerProtocolTCP, structs.ListenerProtocolHTTP} {
		t.Run(string(protocol), func(t *testing.T) {
			t.Parallel()

			snap := apiGatewayTLSSnapshot(t, protocol, &tlsCfg)
			g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
			resources, err := g.makeAPIGatewayListeners("1.2.3.4", snap)
			require.NoError(t, err)

			params := tlsParamsOfChains(t, resources)
			require.NotEmpty(t, params)
			for _, got := range params {
				require.True(t, proto.Equal(want, got), "got TLS parameters %v", got)
			}
		})
	}
}
