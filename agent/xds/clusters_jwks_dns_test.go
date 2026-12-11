// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestMakeJWTProviderCluster_DNS checks the cluster type and the DNS lookup
// family of a remote JWKS cluster.
func TestMakeJWTProviderCluster_DNS(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		jwksCluster *structs.JWKSCluster
		wantType    envoy_cluster_v3.Cluster_DiscoveryType
		wantFamily  envoy_cluster_v3.Cluster_DnsLookupFamily
	}{
		"no jwks cluster": {
			jwksCluster: nil,
			wantType:    envoy_cluster_v3.Cluster_STRICT_DNS,
			wantFamily:  envoy_cluster_v3.Cluster_V4_PREFERRED,
		},
		"strict dns": {
			jwksCluster: &structs.JWKSCluster{DiscoveryType: structs.DiscoveryTypeStrictDNS},
			wantType:    envoy_cluster_v3.Cluster_STRICT_DNS,
			wantFamily:  envoy_cluster_v3.Cluster_V4_PREFERRED,
		},
		"logical dns": {
			jwksCluster: &structs.JWKSCluster{DiscoveryType: structs.DiscoveryTypeLogicalDNS},
			wantType:    envoy_cluster_v3.Cluster_LOGICAL_DNS,
			wantFamily:  envoy_cluster_v3.Cluster_ALL,
		},
		"static": {
			jwksCluster: &structs.JWKSCluster{DiscoveryType: structs.DiscoveryTypeStatic},
			wantType:    envoy_cluster_v3.Cluster_STATIC,
			wantFamily:  envoy_cluster_v3.Cluster_AUTO,
		},
	}
	for name, tc := range cases {
		tc := tc
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := &structs.JWTProviderConfigEntry{
				Kind: structs.JWTProvider,
				Name: "okta",
				JSONWebKeySet: &structs.JSONWebKeySet{Remote: &structs.RemoteJWKS{
					URI:         "https://example-okta.com/.well-known/jwks.json",
					JWKSCluster: tc.jwksCluster,
				}},
			}
			cluster, err := makeJWTProviderCluster(provider)
			require.NoError(t, err)
			require.Equal(t, tc.wantType, cluster.GetType())
			require.Equal(t, tc.wantFamily, cluster.DnsLookupFamily)
		})
	}
}
