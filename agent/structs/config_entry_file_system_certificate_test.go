// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

func TestFileSystemCertificate(t *testing.T) {
	entry := func(cert, key string) *FileSystemCertificateConfigEntry {
		return &FileSystemCertificateConfigEntry{Kind: FileSystemCertificate, Name: "cert", Certificate: cert, PrivateKey: key}
	}
	testConfigEntryNormalizeAndValidate(t, map[string]configEntryTestcase{
		"valid":                {entry: entry("/certs/a.crt", "/certs/a.key"), expectUnchanged: true},
		"no certificate":       {entry: entry("", "/certs/a.key"), validateErr: "Certificate is required"},
		"no private key":       {entry: entry("/certs/a.crt", ""), validateErr: "PrivateKey is required"},
		"relative certificate": {entry: entry("certs/a.crt", "/certs/a.key"), validateErr: "Certificate must be the absolute path of a file"},
		"relative private key": {entry: entry("/certs/a.crt", "a.key"), validateErr: "PrivateKey must be the absolute path of a file"},
		"control character":    {entry: entry("/certs/a.crt\n", "/certs/a.key"), validateErr: "Certificate must be the absolute path of a file"},
	})
}

// TestFileSystemCertificate_ErrorHidesValue verifies that the error does not
// contain the field. An operator can put a private key there by mistake.
func TestFileSystemCertificate_ErrorHidesValue(t *testing.T) {
	const value = "PEM data of the operator"
	err := (&FileSystemCertificateConfigEntry{Certificate: "/certs/a.crt", PrivateKey: value}).Validate()
	require.Error(t, err)
	require.NotContains(t, err.Error(), value)
}

func TestFileSystemCertificate_ACLs(t *testing.T) {
	entry := &FileSystemCertificateConfigEntry{Kind: FileSystemCertificate, Name: "cert"}
	for rules, expect := range map[string]struct{ read, write bool }{
		``:                                    {},
		`mesh: "read"`:                        {read: true},
		`mesh: "write"`:                       {read: true, write: true},
		`operator: "write"`:                   {read: true, write: true},
		`service_prefix: "": policy: "write"`: {},
	} {
		policy, err := acl.NewPolicyFromSource(rules, nil, nil)
		require.NoError(t, err)
		authorizer, err := acl.NewPolicyAuthorizerWithDefaults(acl.DenyAll(), []*acl.Policy{policy}, nil)
		require.NoError(t, err)
		require.Equal(t, expect.read, entry.CanRead(authorizer) == nil, rules)
		require.Equal(t, expect.write, entry.CanWrite(authorizer) == nil, rules)
	}
}

// TestAPIGateway_CertificateKinds verifies the certificate kinds of a listener.
func TestAPIGateway_CertificateKinds(t *testing.T) {
	for kind, valid := range map[string]bool{InlineCertificate: true, FileSystemCertificate: true, ServiceDefaults: false} {
		refs := []ResourceReference{{Kind: kind, Name: "cert"}}
		gateway := &APIGatewayConfigEntry{Kind: APIGateway, Name: "gw", Listeners: []APIGatewayListener{{
			Name: "listener", Port: 8443, Protocol: ListenerProtocolHTTP,
			TLS: APIGatewayTLSConfiguration{Certificates: refs},
		}}}
		require.NoError(t, gateway.Normalize())
		bound := &BoundAPIGatewayConfigEntry{
			Kind: BoundAPIGateway, Name: "gw",
			Listeners: []BoundAPIGatewayListener{{Name: "listener", Certificates: refs}},
		}
		require.Equal(t, valid, gateway.Validate() == nil, kind)
		require.Equal(t, valid, bound.Validate() == nil, kind)
	}
}
