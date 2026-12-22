// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParse_NamespaceBlocks(t *testing.T) {
	rules := `
key_prefix: "": policy: "read"
namespace: "team-a": {
	policy: "write"
	acl: "read"
	key_prefix: "app/": policy: "write"
	service: web: policy: "write"
}
namespace_prefix: "team-": {
	service_prefix: "": policy: "read"
}
`
	p, err := NewPolicyFromSource(rules, nil, nil)
	require.NoError(t, err)
	require.Len(t, p.Namespaces, 1)
	require.Equal(t, "team-a", p.Namespaces[0].Name)
	require.Equal(t, PolicyWrite, p.Namespaces[0].Policy)
	require.Equal(t, PolicyRead, p.Namespaces[0].ACL)
	require.Len(t, p.Namespaces[0].KeyPrefixes, 1)
	require.Len(t, p.NamespacePrefixes, 1)
	require.Equal(t, "team-", p.NamespacePrefixes[0].Name)

	_, err = NewPolicyFromSource(`namespace: "Team_A": {}`, nil, nil)
	require.ErrorIs(t, err, ErrInvalidNamespaceName)

	_, err = NewPolicyFromSource(`namespace: "team-a": operator: "read"`, nil, nil)
	require.Error(t, err, "a namespace block cannot have an operator rule")

	_, err = NewPolicyFromSource(`namespace: "team-a": key: k: policy: "bad"`, nil, nil)
	require.Error(t, err)
}

func TestParse_NamespacedPolicyLimits(t *testing.T) {
	meta := &EnterprisePolicyMeta{Namespace: "team-a"}
	for name, rules := range map[string]string{
		"namespace block": `namespace: "team-b": key_prefix: "": policy: "read"`,
		"operator":        `operator: "read"`,
		"keyring":         `keyring: "read"`,
		"event":           `event_prefix: "": policy: "read"`,
		"query":           `query_prefix: "": policy: "read"`,
		"node write":      `node_prefix: "": policy: "write"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewPolicyFromSource(rules, nil, meta)
			require.ErrorIs(t, err, errNamespacedPolicyRule)
		})
	}

	_, err := NewPolicyFromSource(`node_prefix: "": policy: "read"
service_prefix: "": policy: "write"`, nil, meta)
	require.NoError(t, err)
}

func testNamespacedAuthz(t *testing.T, home string, rules ...string) Authorizer {
	t.Helper()
	policies := make([]*Policy, 0, len(rules))
	for _, r := range rules {
		p, err := NewPolicyFromSource(r, nil, nil)
		require.NoError(t, err)
		policies = append(policies, p)
	}
	decider, err := NewPolicyAuthorizer(policies, &Config{EnterpriseConfig: EnterpriseConfig{TokenNamespace: home}})
	require.NoError(t, err)
	return decider
}

func TestNamespacedAuthorizer_DefaultToken(t *testing.T) {
	decider := testNamespacedAuthz(t, "",
		`key_prefix: "": policy: "read"
operator: "write"
namespace: "team-a": key_prefix: "app/": policy: "write"`,
		`namespace_prefix: "team-": key_prefix: "": policy: "read"
namespace_prefix: "": service_prefix: "": policy: "read"`,
	)
	def := &AuthorizerContext{}
	teamA := &AuthorizerContext{Namespace: "team-a"}
	teamB := &AuthorizerContext{Namespace: "team-b"}
	other := &AuthorizerContext{Namespace: "other"}

	require.Equal(t, Allow, decider.KeyRead("x", def), "the top-level rules apply in default")
	require.Equal(t, Deny, decider.KeyWrite("x", def), "the read rule denies a write")
	require.Equal(t, Allow, decider.KeyWrite("app/x", teamA), "the exact block")
	require.Equal(t, Allow, decider.KeyRead("x", teamA), "the prefix block after the exact block")
	require.Equal(t, Allow, decider.KeyRead("x", teamB), "the longest prefix block")
	require.Equal(t, Default, decider.ServiceRead("web", teamB), "only the longest prefix block applies")
	require.Equal(t, Allow, decider.ServiceRead("web", other), "the empty prefix matches each namespace")
	require.Equal(t, Default, decider.KeyRead("x", other), "the top-level rules do not apply in another namespace")
	require.Equal(t, Allow, decider.KeyRead("x", &AuthorizerContext{Namespace: WildcardName}), "the wildcard uses the namespace of the token")
	require.Equal(t, Allow, decider.KeyRead("x", nil), "a nil context is the namespace default")
	require.Equal(t, Allow, decider.OperatorWrite(teamA), "a global rule ignores the namespace")
}

func TestNamespacedAuthorizer_NamespacedToken(t *testing.T) {
	decider := testNamespacedAuthz(t, "team-a",
		`key_prefix: "": policy: "write"
node_prefix: "": policy: "write"
operator: "write"
mesh: "write"
agent_prefix: "": policy: "read"
namespace: "team-b": key_prefix: "": policy: "write"`,
	)
	teamA := &AuthorizerContext{Namespace: "team-a"}
	teamB := &AuthorizerContext{Namespace: "team-b"}

	require.Equal(t, Allow, decider.KeyWrite("x", teamA), "the top-level rules apply in the namespace of the token")
	require.Equal(t, Default, decider.KeyWrite("x", nil), "no access in default")
	require.Equal(t, Default, decider.KeyWrite("x", teamB), "the blocks of a linked policy do not apply")
	require.Equal(t, Allow, decider.NodeRead("n", teamA))
	require.Equal(t, Default, decider.NodeWrite("n", teamA), "no node write")
	require.Equal(t, Default, decider.OperatorWrite(teamA), "no global rules")
	require.Equal(t, Default, decider.MeshWrite(teamA))
	require.Equal(t, Default, decider.AgentRead("n", teamA))
	require.Equal(t, Default, decider.Snapshot(teamA))
}

func TestNewPolicyAuthorizer_DefaultTokenWithoutBlocks(t *testing.T) {
	decider := testNamespacedAuthz(t, "", `key_prefix: "": policy: "write"`)
	require.Equal(t, Allow, decider.KeyWrite("k", nil))
	require.Equal(t, Default, decider.KeyWrite("k", &AuthorizerContext{Namespace: "team-a"}),
		"the top-level rules of a token in default do not apply in another namespace")
}

func TestEnterpriseMeta_FillAuthzContext(t *testing.T) {
	var ctx AuthorizerContext
	m := EnterpriseMeta{Namespace: "Team-A"}
	m.FillAuthzContext(&ctx)
	require.Equal(t, "team-a", ctx.Namespace)

	m = EnterpriseMeta{Namespace: DefaultNamespaceName}
	m.FillAuthzContext(&ctx)
	require.Equal(t, "", ctx.Namespace)
}

func TestNamespaceAccess(t *testing.T) {
	blocks := testNamespacedAuthz(t, "",
		`namespace: "team-a": policy: "write"
namespace: "team-b": key_prefix: "": policy: "read"
namespace: "team-c": policy: "deny"
namespace_prefix: "ops-": policy: "read"`)
	chained := NewChainedAuthorizer([]Authorizer{blocks, DenyAll()})

	require.NoError(t, NamespaceWriteAllowed(chained, "", "team-a"))
	require.NoError(t, NamespaceReadAllowed(chained, "", "team-a"))
	require.Error(t, NamespaceWriteAllowed(chained, "", "team-b"), "a block without a policy gives only read")
	require.NoError(t, NamespaceReadAllowed(chained, "", "team-b"))
	require.Error(t, NamespaceReadAllowed(chained, "", "team-c"))
	require.NoError(t, NamespaceReadAllowed(chained, "", "ops-1"))
	require.Error(t, NamespaceWriteAllowed(chained, "", "ops-1"))
	require.Error(t, NamespaceReadAllowed(chained, "", "other"))
	require.NoError(t, NamespaceReadAllowed(chained, "", "default"), "a token in default can read default")

	home := NewChainedAuthorizer([]Authorizer{testNamespacedAuthz(t, "team-x", `key_prefix: "": policy: "read"`), DenyAll()})
	require.NoError(t, NamespaceReadAllowed(home, "", "team-x"), "a token can read its own namespace")
	require.Error(t, NamespaceWriteAllowed(home, "", "team-x"))
	require.Error(t, NamespaceReadAllowed(home, "", "default"))

	require.NoError(t, NamespaceWriteAllowed(ManageAll(), "", "any"), "operator write gives each namespace")
	require.NoError(t, NamespaceReadAllowed(AllowAll().ToAllowAuthorizer(), "", "any"))
}

// TestNamespacedAuthorizer_NodeRead reads and writes a node for a service in
// a namespace. The nodes are not in a namespace. So the top-level node rules
// of a token in default apply after the blocks, for a read and for a write.
func TestNamespacedAuthorizer_NodeRead(t *testing.T) {
	teamA := &AuthorizerContext{Namespace: "team-a"}
	for name, tc := range map[string]struct {
		rules, home string
		read, write EnforcementDecision
	}{
		"top-level rule":       {`node_prefix: "": policy: "write"`, "", Allow, Allow},
		"top-level read":       {`node_prefix: "": policy: "read"`, "", Allow, Deny},
		"top-level deny":       {`node_prefix: "": policy: "deny"`, "", Deny, Deny},
		"no node rule":         {`namespace: "team-a": service_prefix: "": policy: "read"`, "", Default, Default},
		"rule of the block":    {`namespace: "team-a": node_prefix: "": policy: "read"`, "", Allow, Deny},
		"deny of the block":    {"node_prefix: \"\": policy: \"read\"\nnamespace: \"team-a\": node_prefix: \"\": policy: \"deny\"", "", Deny, Deny},
		"token in a namespace": {`node_prefix: "": policy: "read"`, "team-b", Default, Default},
	} {
		t.Run(name, func(t *testing.T) {
			policy, err := NewPolicyFromSource(tc.rules, nil, nil)
			require.NoError(t, err)
			authz, err := newNamespacedAuthorizer(policy, tc.home, nil)
			require.NoError(t, err)
			require.Equal(t, tc.read, authz.NodeRead("n", teamA))
			require.Equal(t, tc.read, authz.NodeReadAll(teamA))
			require.Equal(t, tc.write, authz.NodeWrite("n", teamA))
		})
	}
}
