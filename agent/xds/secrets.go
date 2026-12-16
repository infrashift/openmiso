// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
)

// secretsFromSnapshot returns the "secrets" of the snapshot in the
// format of the xDS API
func (s *ResourceGenerator) secretsFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy,
		structs.ServiceKindTerminatingGateway,
		structs.ServiceKindMeshGateway,
		structs.ServiceKindIngressGateway:
		return nil, nil
	case structs.ServiceKindAPIGateway:
		return apiGatewaySecrets(cfgSnap), nil
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}

// apiGatewaySecrets returns the certificates of each listener that has a
// file-system-certificate (ADR-0031). Envoy watches the files of a certificate
// only when the certificate comes from a secret.
func apiGatewaySecrets(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var secrets []proto.Message
	seen := map[string]struct{}{}
	for name := range cfgSnap.APIGateway.BoundListeners {
		refs := cfgSnap.APIGateway.BoundListeners[name].Certificates
		if !hasFileCertificate(refs) {
			continue
		}
		for i := range refs {
			secretName := certificateSecretName(&refs[i])
			if _, ok := seen[secretName]; ok {
				continue
			}
			cert := secretCertificate(cfgSnap, &refs[i])
			if cert == nil {
				continue
			}
			seen[secretName] = struct{}{}
			secrets = append(secrets, &envoy_tls_v3.Secret{
				Name: secretName,
				Type: &envoy_tls_v3.Secret_TlsCertificate{TlsCertificate: cert},
			})
		}
	}
	return secrets
}

// hasFileCertificate tells if a listener has a certificate in files. Envoy
// ignores the secrets of a TLS context that also has an inline certificate. So
// such a listener gets all its certificates from secrets.
func hasFileCertificate(refs []structs.ResourceReference) bool {
	for i := range refs {
		if refs[i].Kind == structs.FileSystemCertificate {
			return true
		}
	}
	return false
}

// certificateSecretName returns the name of the secret of a certificate. Two
// certificates with different kinds or tenancies can have the same name.
func certificateSecretName(ref *structs.ResourceReference) string {
	return fmt.Sprintf("%s/%s/%s/%s", ref.Kind, ref.PartitionOrDefault(), ref.NamespaceOrDefault(), ref.Name)
}

// secretCertificate returns the certificate of a reference. It returns nil when
// the snapshot does not have the config entry yet.
func secretCertificate(cfgSnap *proxycfg.ConfigSnapshot, ref *structs.ResourceReference) *envoy_tls_v3.TlsCertificate {
	if ref.Kind == structs.FileSystemCertificate {
		cert, ok := cfgSnap.APIGateway.FileCertificates.Get(*ref)
		if !ok {
			return nil
		}
		return &envoy_tls_v3.TlsCertificate{
			CertificateChain: fileDataSource(cert.Certificate),
			PrivateKey:       fileDataSource(cert.PrivateKey),
		}
	}
	cert, ok := cfgSnap.APIGateway.Certificates.Get(*ref)
	if !ok {
		return nil
	}
	return makeInlineTLSCertificate(cert)
}

func fileDataSource(path string) *envoy_core_v3.DataSource {
	return &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_Filename{Filename: path}}
}

// makeSecretTLSContext returns a TLS context that gets its certificates from
// secrets on the xDS stream. Envoy selects the certificate with the SNI of the
// connection. It uses the first certificate when no certificate has the host.
func makeSecretTLSContext(tlsCfg *structs.GatewayTLSConfig, secretNames []string) *envoy_tls_v3.CommonTlsContext {
	configs := make([]*envoy_tls_v3.SdsSecretConfig, 0, len(secretNames))
	for _, name := range secretNames {
		configs = append(configs, &envoy_tls_v3.SdsSecretConfig{
			Name: name,
			SdsConfig: &envoy_core_v3.ConfigSource{
				ConfigSourceSpecifier: &envoy_core_v3.ConfigSource_Ads{Ads: &envoy_core_v3.AggregatedConfigSource{}},
				ResourceApiVersion:    envoy_core_v3.ApiVersion_V3,
			},
		})
	}
	return &envoy_tls_v3.CommonTlsContext{
		TlsParams:                      makeTLSParametersFromGatewayTLSConfig(*tlsCfg),
		TlsCertificateSdsSecretConfigs: configs,
	}
}
