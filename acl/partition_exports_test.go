// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeExports is an ExportFetcher with fixed exports. A key is
// "<partition>/<namespace>/<service>/<consumer>" or
// "<partition>/<node>/<consumer>".
type fakeExports struct {
	services, nodes map[string]bool
}

func (f *fakeExports) ServiceExported(partition, ns, service, consumer string) bool {
	return f.services[PartitionOrDefault(partition)+"/"+NamespaceOrDefault(ns)+"/"+service+"/"+PartitionOrDefault(consumer)]
}

func (f *fakeExports) NodeExported(partition, node, consumer string) bool {
	return f.nodes[PartitionOrDefault(partition)+"/"+node+"/"+PartitionOrDefault(consumer)]
}

// exportedAuthz gives the authorizer of rules for a token in the default
// namespace of the partition, with the exports.
func exportedAuthz(t *testing.T, rules, partition string, exports ExportFetcher) Authorizer {
	t.Helper()
	p, err := NewPolicyFromSource(rules, nil, &EnterprisePolicyMeta{Partition: partition})
	require.NoError(t, err)
	authz, err := NewPolicyAuthorizer([]*Policy{p}, &Config{EnterpriseConfig: EnterpriseConfig{TokenPartition: partition, Exports: exports}})
	require.NoError(t, err)
	return authz
}

// TestPartitionedAuthorizer_Exports checks the read access that an export
// gives to a token of the consumer partition (ADR-0025 batch 7c).
func TestPartitionedAuthorizer_Exports(t *testing.T) {
	t.Parallel()
	exports := &fakeExports{
		services: map[string]bool{
			"p1/default/web/p2":               true,
			"p1/default/web-sidecar-proxy/p2": true,
			"p1/default/db/p2":                true,
			"p1/team-a/api/p2":                true,
			"p1/default/web/default":          true,
		},
		nodes: map[string]bool{"p1/n1/p2": true, "p1/n2/p2": true},
	}
	in := func(partition, ns string) *AuthorizerContext {
		return &AuthorizerContext{Partition: partition, Namespace: ns}
	}

	t.Run("token of the consumer", func(t *testing.T) {
		authz := exportedAuthz(t, `
service: web: policy: "write"
service: secret: policy: "read"
node: n1: policy: "write"
node: n3: policy: "read"
namespace: "team-a": service: api: policy: "read"
`, "p2", exports)
		require.Equal(t, Allow, authz.ServiceRead("web", in("p1", "")))
		require.Equal(t, Allow, authz.ServiceRead("web-sidecar-proxy", in("p1", "")), "the rule for the service is sufficient for its proxy")
		require.Equal(t, Allow, authz.ServiceRead("api", in("p1", "team-a")))
		require.Equal(t, Default, authz.ServiceRead("api", in("p1", "")), "the export is for another namespace")
		require.Equal(t, Default, authz.ServiceRead("db", in("p1", "")), "the token has no rule for db")
		require.Equal(t, Default, authz.ServiceRead("secret", in("p1", "")), "p1 does not export secret")
		require.Equal(t, Default, authz.ServiceRead("web", in("p3", "")), "p3 exports nothing")
		require.Equal(t, Default, authz.ServiceRead("web", in("p1", WildcardName)), "a wildcard namespace is not an export")
		require.Equal(t, Default, authz.ServiceRead("web", &AuthorizerContext{Partition: "p1", Peer: "peer1"}), "a service of a peer is not an export")

		require.Equal(t, Allow, authz.NodeRead("n1", in("p1", "")))
		require.Equal(t, Default, authz.NodeRead("n2", in("p1", "")), "the token has no rule for n2")
		require.Equal(t, Default, authz.NodeRead("n3", in("p1", "")), "n3 has no exported service")
	})

	t.Run("an export gives only read access", func(t *testing.T) {
		authz := exportedAuthz(t, `
service_prefix: "": {policy: "write", intentions: "write"}
node_prefix: "": policy: "write"
key_prefix: "": policy: "write"
session_prefix: "": policy: "write"
mesh: "write"
`, "p2", exports)
		ctx := in("p1", "")
		require.Equal(t, Allow, authz.ServiceRead("web", ctx))
		require.Equal(t, Default, authz.ServiceWrite("web", ctx))
		require.Equal(t, Default, authz.ServiceReadAll(ctx))
		require.Equal(t, Default, authz.ServiceWriteAny(ctx))
		require.Equal(t, Default, authz.IntentionRead("web", ctx))
		require.Equal(t, Default, authz.IntentionWrite("web", ctx))
		require.Equal(t, Default, authz.NodeWrite("n1", ctx))
		require.Equal(t, Default, authz.NodeReadAll(ctx))
		require.Equal(t, Default, authz.KeyRead("web", ctx))
		require.Equal(t, Default, authz.SessionRead("n1", ctx))
		require.Equal(t, Default, authz.MeshRead(ctx))
	})

	t.Run("deny rules", func(t *testing.T) {
		authz := exportedAuthz(t, `
service: web: policy: "read"
service: "web-sidecar-proxy": policy: "deny"
service: db: policy: "deny"
`, "p2", exports)
		require.Equal(t, Default, authz.ServiceRead("db", in("p1", "")), "the token denies db in its partition")
		require.Equal(t, Default, authz.ServiceRead("web-sidecar-proxy", in("p1", "")), "a rule for the proxy has precedence")

		authz = exportedAuthz(t, `
service: web: policy: "read"
partition: "p1": service: web: policy: "deny"
`, "", exports)
		require.Equal(t, Deny, authz.ServiceRead("web", in("p1", "")), "a rule for the partition has precedence over an export")
	})

	t.Run("other tokens", func(t *testing.T) {
		rules := `service_prefix: "": policy: "read"
node_prefix: "": policy: "read"`
		require.Equal(t, Allow, exportedAuthz(t, rules, "", exports).ServiceRead("web", in("p1", "")), "default is a consumer of web")
		require.Equal(t, Default, exportedAuthz(t, rules, "", exports).ServiceRead("db", in("p1", "")))
		require.Equal(t, Default, exportedAuthz(t, rules, "p3", exports).ServiceRead("web", in("p1", "")), "p3 is not a consumer")
		require.Equal(t, Default, exportedAuthz(t, rules, "p3", exports).NodeRead("n1", in("p1", "")))
		require.Equal(t, Default, exportedAuthz(t, rules, "p2", nil).ServiceRead("web", in("p1", "")), "without a fetcher an export gives no access")
	})
}
