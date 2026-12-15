// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

// TestNamespacedString checks the string form of an ID or a name in a
// namespace, and that the parser reads each form back (ADR-0024).
func TestNamespacedString(t *testing.T) {
	t.Parallel()
	teamA := NewEnterpriseMetaInDefaultPartition("team-a")
	cases := map[string]struct {
		value   string
		entMeta *acl.EnterpriseMeta
		want    string
	}{
		"default":                {"web", nil, "web"},
		"explicit default":       {"web", DefaultEnterpriseMetaInDefaultPartition(), "web"},
		"default with a slash":   {"web/v2", nil, "default/web/v2"},
		"namespace":              {"web", &teamA, "team-a/web"},
		"namespace with a slash": {"web/v2", &teamA, "team-a/web/v2"},
		"wildcard namespace":     {"*", WildcardEnterpriseMetaInDefaultPartition(), "*/*"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := NamespacedString(tc.value, tc.entMeta)
			require.Equal(t, tc.want, got)
			value, entMeta := ParseNamespacedString(got)
			require.Equal(t, tc.value, value)
			require.Equal(t, tc.entMeta.NamespaceOrDefault(), entMeta.NamespaceOrDefault())
		})
	}

	value, entMeta := ParseNamespacedString("Bad_NS/web")
	require.Equal(t, "Bad_NS/web", value, "a prefix that is not a namespace name stays in the value")
	require.True(t, entMeta.InDefaultNamespace())

	sn := NewServiceName("web", &teamA)
	require.Equal(t, sn, ServiceNameFromString(sn.String()))
	sid := NewServiceID("web-1", &teamA)
	require.Equal(t, sid, ServiceIDFromString(ServiceIDString(sid.ID, &sid.EnterpriseMeta)))

	list := ServiceList{NewServiceName("b", &teamA), NewServiceName("a", &teamA), NewServiceName("z", nil)}
	require.False(t, list.Less(0, 2), "team-a sorts after default")
	require.True(t, list.Less(2, 1))
	require.True(t, list.Less(1, 0))
}

// TestUpstream_DestinationIDIn checks the namespace of an upstream without
// a DestinationNamespace (ADR-0024).
func TestUpstream_DestinationIDIn(t *testing.T) {
	t.Parallel()
	local := NewEnterpriseMetaInDefaultPartition("team-a")

	empty := Upstream{DestinationName: "db"}
	require.Equal(t, "default", nsOf(empty.DestinationID()))
	require.Equal(t, "team-a", nsOf(empty.DestinationIDIn(&local)))

	explicitDefault := Upstream{DestinationName: "db", DestinationNamespace: "default"}
	require.Equal(t, "default", nsOf(explicitDefault.DestinationIDIn(&local)))

	other := Upstream{DestinationName: "db", DestinationNamespace: "team-b"}
	require.Equal(t, "team-b", nsOf(other.DestinationIDIn(&local)))

	peered := Upstream{DestinationName: "db", DestinationPeer: "east"}
	require.Equal(t, "default", nsOf(peered.DestinationIDIn(&local)))
}

// nsOf gives the namespace of the destination psn.
func nsOf(psn PeeredServiceName) string {
	return psn.ServiceName.NamespaceOrDefault()
}

// TestConfigEntry_PartitionKindsInDefaultNamespace checks that the
// proxy-defaults, mesh and jwt-provider entries refuse another namespace.
func TestConfigEntry_PartitionKindsInDefaultNamespace(t *testing.T) {
	t.Parallel()
	teamA := NewEnterpriseMetaInDefaultPartition("team-a")
	for _, entry := range []ConfigEntry{
		&ProxyConfigEntry{Kind: ProxyDefaults, Name: ProxyConfigGlobal, EnterpriseMeta: teamA},
		&MeshConfigEntry{EnterpriseMeta: teamA},
		&JWTProviderConfigEntry{
			Kind: JWTProvider, Name: "okta", EnterpriseMeta: teamA,
			JSONWebKeySet: &JSONWebKeySet{Local: &LocalJWKS{Filename: "jwks.json"}},
		},
	} {
		require.ErrorContains(t, entry.Validate(), "must be in the default namespace", entry.GetKind())
	}
}

// TestDiscoveryChainTargets_Namespace checks that a route, a split, a
// redirect and a failover keep their namespace, and else use the namespace
// of the entry (ADR-0024).
func TestDiscoveryChainTargets_Namespace(t *testing.T) {
	t.Parallel()
	parent := NewEnterpriseMetaInDefaultPartition("team-a")
	require.Equal(t, "team-a", (&ServiceSplit{}).GetEnterpriseMeta(&parent).NamespaceOrDefault())
	require.Equal(t, "team-b", (&ServiceSplit{Namespace: "team-b"}).GetEnterpriseMeta(&parent).NamespaceOrDefault())
	require.Equal(t, "team-b", (&ServiceRouteDestination{Namespace: "team-b"}).GetEnterpriseMeta(&parent).NamespaceOrDefault())
	require.Equal(t, "team-a", (&ServiceResolverRedirect{}).GetEnterpriseMeta(&parent).NamespaceOrDefault())
	require.Equal(t, "team-b", (&ServiceResolverFailover{Namespace: "team-b"}).GetEnterpriseMeta(nil).NamespaceOrDefault())
	require.Equal(t, "default", (&ServiceResolverFailoverTarget{}).GetEnterpriseMeta(nil).NamespaceOrDefault())
	require.Equal(t, "team-b", (&DiscoveryTarget{Namespace: "team-b"}).GetEnterpriseMetadata().NamespaceOrDefault())

	req := DiscoveryChainRequest{}
	req.WithEnterpriseMeta(&parent)
	require.Equal(t, "team-a", req.GetEnterpriseMeta().NamespaceOrDefault())
}
