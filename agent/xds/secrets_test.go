// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	testinf "github.com/infrashift/openmiso/lib/testinf"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func fileCertRef(name string) structs.ResourceReference {
	return structs.ResourceReference{Kind: structs.FileSystemCertificate, Name: name}
}

func inlineCertRef() structs.ResourceReference {
	return structs.ResourceReference{Kind: structs.InlineCertificate, Name: "inline"}
}

// fileCertSnapshot returns the snapshot of a gateway with one listener. The
// snapshot has the config entries of the certificates "file-one", "file-two"
// and "inline" only.
func fileCertSnapshot(t testinf.T, protocol structs.APIGatewayListenerProtocol, refs ...structs.ResourceReference) *proxycfg.ConfigSnapshot {
	parents := []structs.ResourceReference{{Kind: structs.APIGateway, Name: "api-gateway"}}
	var route structs.BoundRoute = &structs.TCPRouteConfigEntry{
		Kind: structs.TCPRoute, Name: "route", Parents: parents,
		Services: []structs.TCPService{{Name: "service"}},
	}
	if protocol == structs.ListenerProtocolHTTP {
		route = &structs.HTTPRouteConfigEntry{
			Kind: structs.HTTPRoute, Name: "route", Parents: parents,
			Rules: []structs.HTTPRouteRule{{Services: []structs.HTTPService{{Name: "service"}}}},
		}
	}

	files := []string{"file-one", "file-two"}
	updates := make([]proxycfg.UpdateEvent, 0, len(files))
	for _, name := range files {
		updates = append(updates, proxycfg.UpdateEvent{
			CorrelationID: "file-system-certificate-config",
			Result: &structs.ConfigEntryResponse{Entry: &structs.FileSystemCertificateConfigEntry{
				Kind:        structs.FileSystemCertificate,
				Name:        name,
				Certificate: "/certs/" + name + ".crt",
				PrivateKey:  "/certs/" + name + ".key",
			}},
		})
	}

	return proxycfg.TestConfigSnapshotAPIGateway(t, "default", nil,
		func(entry *structs.APIGatewayConfigEntry, bound *structs.BoundAPIGatewayConfigEntry) {
			entry.Listeners = []structs.APIGatewayListener{{
				Name: "listener", Protocol: protocol, Port: 8080,
				TLS: structs.APIGatewayTLSConfiguration{Certificates: refs},
			}}
			bound.Listeners = []structs.BoundAPIGatewayListener{{
				Name: "listener", Certificates: refs,
				Routes: []structs.ResourceReference{{Kind: route.GetKind(), Name: "route"}},
			}}
		},
		[]structs.BoundRoute{route},
		[]structs.InlineCertificateConfigEntry{{
			Kind:        structs.InlineCertificate,
			Name:        "inline",
			PrivateKey:  gatewayTestPrivateKey,
			Certificate: gatewayTestCertificate,
		}}, updates)
}

func getFileCertificateGoldenTestCases() []goldenTestCase {
	return []goldenTestCase{
		{
			name: "api-gateway-with-tcp-route-and-file-system-certificate",
			create: func(t testinf.T) *proxycfg.ConfigSnapshot {
				return fileCertSnapshot(t, structs.ListenerProtocolTCP, fileCertRef("file-one"))
			},
		},
		{
			name: "api-gateway-with-http-route-and-mixed-certificates",
			create: func(t testinf.T) *proxycfg.ConfigSnapshot {
				return fileCertSnapshot(t, structs.ListenerProtocolHTTP,
					fileCertRef("file-one"), inlineCertRef(), fileCertRef("file-two"))
			},
		},
	}
}

// TestAPIGatewaySecrets verifies which certificates the server sends as
// secrets, and that the index of the delta stream keeps them.
func TestAPIGatewaySecrets(t *testing.T) {
	cases := map[string]struct {
		refs   []structs.ResourceReference
		expect []string
	}{
		"inline only": {refs: []structs.ResourceReference{inlineCertRef()}},
		"file only": {
			refs:   []structs.ResourceReference{fileCertRef("file-one")},
			expect: []string{"file-system-certificate/default/default/file-one"},
		},
		"mixed with a duplicate": {
			refs: []structs.ResourceReference{fileCertRef("file-one"), inlineCertRef(), fileCertRef("file-one")},
			expect: []string{
				"file-system-certificate/default/default/file-one",
				"inline-certificate/default/default/inline",
			},
		},
		"entry not in the snapshot": {
			refs:   []structs.ResourceReference{fileCertRef("absent"), fileCertRef("file-two")},
			expect: []string{"file-system-certificate/default/default/file-two"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			snap := fileCertSnapshot(t, structs.ListenerProtocolTCP, tc.refs...)
			g := NewResourceGenerator(t.Context(), testutil.Logger(t), nil, false)
			res, err := g.AllResourcesFromSnapshot(snap)
			require.NoError(t, err)

			index := xdscommon.Clone(xdscommon.IndexResources(testutil.Logger(t), res)).Index[xdscommon.SecretType]
			names := make([]string, 0, len(index))
			for name, msg := range index {
				names = append(names, name)
				require.IsType(t, &envoy_tls_v3.Secret{}, msg)
			}
			require.ElementsMatch(t, tc.expect, names)
		})
	}
}

// TestSecretTLSContext_NoInlineCertificate verifies that a TLS context with
// secrets has no inline certificate. Envoy ignores the secrets if it has one.
func TestSecretTLSContext_NoInlineCertificate(t *testing.T) {
	refs := []structs.ResourceReference{inlineCertRef(), fileCertRef("file-one")}
	snap := fileCertSnapshot(t, structs.ListenerProtocolHTTP, refs...)
	for _, ready := range getReadyListeners(snap) {
		in, err := newAPIGatewayListenerInput(snap, ready)
		require.NoError(t, err)
		require.Empty(t, in.certs)

		tlsContext := makeSecretTLSContext(in.tlsCfg, in.secretNames)
		require.Empty(t, tlsContext.TlsCertificates)
		require.Len(t, tlsContext.TlsCertificateSdsSecretConfigs, 2)
		require.Equal(t, "inline-certificate/default/default/inline", tlsContext.TlsCertificateSdsSecretConfigs[0].Name,
			"the first certificate of the listener is the default certificate of Envoy")
	}
}
