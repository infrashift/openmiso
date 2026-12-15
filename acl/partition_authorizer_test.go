// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParse_PartitionBlocks(t *testing.T) {
	rules := `
partition: "p1": {
	mesh: "write"
	peering: "read"
	node_prefix: "": policy: "write"
	service: web: policy: "read"
	namespace: "team-a": {
		service: api: policy: "write"
	}
}
partition_prefix: "dev-": {
	key_prefix: "": policy: "read"
}
`
	p, err := NewPolicyFromSource(rules, nil, nil)
	require.NoError(t, err)
	require.Len(t, p.Partitions, 1)
	b := p.Partitions[0]
	require.Equal(t, "p1", b.Name)
	require.Equal(t, PolicyWrite, b.Mesh)
	require.Equal(t, PolicyRead, b.Peering)
	require.Len(t, b.NodePrefixes, 1)
	require.Len(t, b.Namespaces, 1)
	require.Equal(t, "team-a", b.Namespaces[0].Name)
	require.Len(t, p.PartitionPrefixes, 1)

	_, err = NewPolicyFromSource(`partition: "P_1": {}`, nil, nil)
	require.ErrorIs(t, err, ErrInvalidPartitionName)
	for _, rule := range []string{
		`partition: "p1": operator: "read"`,
		`partition: "p1": keyring: "read"`,
		`partition: "p1": event: x: policy: "read"`,
		`partition: "p1": query: x: policy: "read"`,
		`partition: "p1": agent: x: policy: "read"`,
		`partition: "p1": partition: "p2": {}`,
	} {
		_, err = NewPolicyFromSource(rule, nil, nil)
		require.Error(t, err, rule)
	}
}

func TestParse_PartitionedPolicy(t *testing.T) {
	meta := &EnterprisePolicyMeta{Partition: "p1"}
	_, err := NewPolicyFromSource(`node_prefix: "": policy: "write"
namespace: "team-a": service: web: policy: "write"`, nil, meta)
	require.NoError(t, err, "a policy in a partition can write its nodes and have namespace blocks")
	for _, rule := range []string{
		`partition: "p2": {}`,
		`operator: "read"`,
		`keyring: "read"`,
		`event_prefix: "": policy: "read"`,
		`query_prefix: "": policy: "read"`,
	} {
		_, err = NewPolicyFromSource(rule, nil, meta)
		require.ErrorIs(t, err, errPartitionedPolicyRule, rule)
	}
	_, err = NewPolicyFromSource(`partition: "p2": {}`, nil, &EnterprisePolicyMeta{Namespace: "team-a"})
	require.ErrorIs(t, err, errNamespacedPolicyRule)
}

func TestMergePolicies_PartitionBlocks(t *testing.T) {
	a, err := NewPolicyFromSource(`partition: "p1": service: web: policy: "read"`, nil, nil)
	require.NoError(t, err)
	b, err := NewPolicyFromSource(`partition: "p1": {
	service: web: policy: "write"
	namespace: "team-a": key_prefix: "": policy: "read"
}`, nil, nil)
	require.NoError(t, err)
	merged := MergePolicies([]*Policy{a, b})
	require.Len(t, merged.Partitions, 1)
	require.Len(t, merged.Partitions[0].Services, 1)
	require.Equal(t, PolicyWrite, merged.Partitions[0].Services[0].Policy, "the stronger rule stays")
	require.Len(t, merged.Partitions[0].Namespaces, 1)
}

// partitionedAuthz gives the authorizer of rules for a token in the
// partition and the namespace.
func partitionedAuthz(t *testing.T, rules, partition, ns string) Authorizer {
	t.Helper()
	meta := &EnterprisePolicyMeta{Partition: partition, Namespace: ns}
	p, err := NewPolicyFromSource(rules, nil, meta)
	require.NoError(t, err)
	authz, err := NewPolicyAuthorizer([]*Policy{p}, &Config{EnterpriseConfig: EnterpriseConfig{TokenPartition: partition, TokenNamespace: ns}})
	require.NoError(t, err)
	return authz
}

func TestPartitionedAuthorizer(t *testing.T) {
	in := func(partition, ns string) *AuthorizerContext {
		return &AuthorizerContext{Partition: partition, Namespace: ns}
	}

	t.Run("default token with partition blocks", func(t *testing.T) {
		decider := partitionedAuthz(t, `
service_prefix: "": policy: "write"
operator: "read"
partition: "p1": {
	service: web: policy: "read"
	node_prefix: "": policy: "write"
	mesh: "read"
	namespace: "team-a": service: api: policy: "write"
}
partition_prefix: "dev-": key_prefix: "": policy: "read"
`, "", "")
		require.Equal(t, Allow, decider.ServiceWrite("db", in("", "")), "the top-level rules apply in default")
		require.Equal(t, Default, decider.ServiceWrite("db", in("p1", "")), "the top-level rules do not apply in p1")
		require.Equal(t, Allow, decider.ServiceRead("web", in("p1", "")))
		require.Equal(t, Deny, decider.ServiceWrite("web", in("p1", "")), "the read rule denies a write")
		require.Equal(t, Allow, decider.ServiceWrite("api", in("p1", "team-a")))
		require.Equal(t, Default, decider.ServiceRead("web", in("p1", "team-a")),
			"the top-level rules of a block apply only in its default namespace")
		require.Equal(t, Allow, decider.NodeWrite("n1", in("p1", "")))
		require.Equal(t, Default, decider.NodeWrite("n1", in("p2", "")))
		require.Equal(t, Allow, decider.MeshRead(in("p1", "")))
		require.Equal(t, Default, decider.MeshRead(in("p2", "")), "no rule applies in p2")
		require.Equal(t, Allow, decider.KeyRead("k", in("dev-1", "")))
		require.Equal(t, Default, decider.KeyRead("k", in("prod", "")))
		require.Equal(t, Allow, decider.OperatorRead(in("p1", "")), "operator rules apply to the whole cluster")
		require.Equal(t, Allow, decider.ServiceWrite("db", in(WildcardPartitionName, "")), "the wildcard is the partition of the token")
	})

	t.Run("token in a partition", func(t *testing.T) {
		decider := partitionedAuthz(t, `
service_prefix: "": policy: "write"
node_prefix: "": policy: "write"
agent_prefix: "": policy: "read"
namespace: "team-a": key_prefix: "": policy: "write"
`, "p1", "")
		require.Equal(t, Allow, decider.ServiceWrite("web", in("p1", "")))
		require.Equal(t, Default, decider.ServiceWrite("web", in("", "")), "the rules do not apply in another partition")
		require.Equal(t, Default, decider.ServiceRead("web", in("p2", "")))
		require.Equal(t, Allow, decider.NodeWrite("n1", in("p1", "")))
		require.Equal(t, Default, decider.NodeWrite("n1", in("", "")))
		require.Equal(t, Allow, decider.AgentRead("n1", in("p1", "")))
		require.Equal(t, Allow, decider.KeyWrite("k", in("p1", "team-a")))
		require.Equal(t, Default, decider.KeyWrite("k", in("", "team-a")))
		require.Equal(t, Default, decider.OperatorRead(in("p1", "")))
		require.Equal(t, Default, decider.Snapshot(nil))
	})

	t.Run("token in a namespace of a partition", func(t *testing.T) {
		decider := partitionedAuthz(t, `service_prefix: "": policy: "write"`, "p1", "team-a")
		require.Equal(t, Allow, decider.ServiceWrite("web", in("p1", "team-a")))
		require.Equal(t, Default, decider.ServiceWrite("web", in("p1", "")))
		require.Equal(t, Default, decider.ServiceWrite("web", in("", "team-a")))
	})
}

func TestPartitionAccess(t *testing.T) {
	ownP1 := partitionedAuthz(t, `service_prefix: "": policy: "read"`, "p1", "")
	require.NoError(t, PartitionReadAllowed(ownP1, "p1"), "a token can read its own partition")
	require.NoError(t, PartitionReadAllowed(ownP1, "P1"))
	require.Error(t, PartitionReadAllowed(ownP1, "p2"))
	require.Error(t, PartitionWriteAllowed(ownP1, "p1"))

	operator := partitionedAuthz(t, `operator: "read"`, "", "")
	require.NoError(t, PartitionReadAllowed(operator, "p2"))
	require.Error(t, PartitionWriteAllowed(operator, "p2"))
	require.NoError(t, PartitionWriteAllowed(ManageAll(), "p2"))

	blocks := partitionedAuthz(t, `partition: "p1": namespace: "team-a": policy: "write"`, "", "")
	require.NoError(t, PartitionReadAllowed(blocks, "p1"), "a partition block gives read access to its partition")
	require.Error(t, PartitionReadAllowed(blocks, "p2"))
	require.Error(t, PartitionWriteAllowed(blocks, "p1"))
	require.NoError(t, NamespaceWriteAllowed(blocks, "p1", "team-a"))
	require.Error(t, NamespaceWriteAllowed(blocks, "", "team-a"), "the block applies only in its partition")
	require.Error(t, NamespaceReadAllowed(ownP1, "", "default"))
	require.NoError(t, NamespaceReadAllowed(ownP1, "p1", "default"), "a token can read its own namespace")
}
