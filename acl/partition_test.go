// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidatePartitionName(t *testing.T) {
	t.Parallel()
	good := []string{"a", "team-1", "0", "a0-b1", strings.Repeat("a", MaxPartitionNameLength)}
	for _, name := range good {
		require.NoError(t, ValidatePartitionName(name), name)
	}
	bad := []string{"", "-a", "a-", "Team", "a_b", "a.b", "*", "a b", strings.Repeat("a", MaxPartitionNameLength+1)}
	for _, name := range bad {
		require.ErrorIs(t, ValidatePartitionName(name), ErrInvalidPartitionName, name)
	}
}

func TestNormalizePartition(t *testing.T) {
	t.Parallel()
	require.Empty(t, NormalizePartition(""))
	require.Empty(t, NormalizePartition("default"))
	require.Empty(t, NormalizePartition("Default"))
	require.Equal(t, "team-1", NormalizePartition("Team-1"))
	require.Equal(t, WildcardPartitionName, NormalizePartition(WildcardPartitionName))
	require.Equal(t, DefaultPartitionName, PartitionOrDefault(""))
	require.Equal(t, "team-1", PartitionOrDefault("Team-1"))
	require.True(t, IsDefaultPartition("DEFAULT"))
	require.False(t, IsDefaultPartition("team-1"))
	require.True(t, EqualPartitions("", "default"))
	require.False(t, EqualPartitions("a", "b"))
}

func TestEnterpriseMeta_Partition(t *testing.T) {
	t.Parallel()
	def := EnterpriseMeta{}
	named := EnterpriseMeta{Partition: "Team-1"}
	wild := EnterpriseMeta{Partition: WildcardPartitionName}

	require.Equal(t, DefaultPartitionName, def.PartitionOrDefault())
	require.Empty(t, def.PartitionOrEmpty())
	require.True(t, def.InDefaultPartition())
	require.False(t, named.InDefaultPartition())
	require.Equal(t, "team-1", named.PartitionOrEmpty())

	require.True(t, def.IsSame(&EnterpriseMeta{Partition: "default"}))
	require.False(t, def.IsSame(&named))
	require.False(t, named.IsSame(&EnterpriseMeta{Partition: "team-1", Namespace: "a"}),
		"the same partition with another namespace is not the same")
	require.True(t, wild.Matches(&named))
	require.False(t, def.Matches(&named))
	require.False(t, (&EnterpriseMeta{Namespace: WildcardName}).Matches(&named),
		"a wildcard namespace does not match another partition")
	require.True(t, (&EnterpriseMeta{Partition: "team-1", Namespace: WildcardName}).Matches(
		&EnterpriseMeta{Partition: "team-1", Namespace: "a"}))
	require.True(t, def.LessThan(&named))
	require.True(t, (&EnterpriseMeta{Partition: "a", Namespace: "z"}).LessThan(&EnterpriseMeta{Partition: "b"}),
		"the partition sorts first")
	require.Equal(t, len("Team-1"), named.EstimateSize())

	wns := named.WithWildcardNamespace()
	require.Equal(t, "Team-1", wns.Partition)
	require.Equal(t, WildcardName, wns.Namespace)

	ctx := AuthorizerContext{}
	(&EnterpriseMeta{Partition: "Team-1", Namespace: "a"}).FillAuthzContext(&ctx)
	require.Equal(t, "team-1", ctx.PartitionOrEmpty())
	require.Equal(t, "a", ctx.NamespaceOrEmpty())
	require.Empty(t, (*AuthorizerContext)(nil).PartitionOrEmpty())
}

func TestEnterpriseMeta_PartitionMerge(t *testing.T) {
	t.Parallel()
	m := EnterpriseMeta{Namespace: "a"}
	m.Merge(&EnterpriseMeta{Partition: "p", Namespace: "b"})
	require.Equal(t, "p", m.Partition, "merge fills an empty partition")
	require.Equal(t, "a", m.Namespace, "merge keeps a namespace that m has")

	m = EnterpriseMeta{}
	m.MergeNoWildcard(&EnterpriseMeta{Partition: WildcardPartitionName, Namespace: "b"})
	require.Empty(t, m.Partition, "a wildcard partition is not copied")
	require.Equal(t, "b", m.Namespace)

	m.OverridePartition("Default")
	require.Empty(t, m.Partition)
	m.OverridePartition("P")
	require.Equal(t, "p", m.Partition)
	m.UnsetPartition()
	require.Empty(t, m.Partition)

	var nilMeta *EnterpriseMeta
	nilMeta.OverridePartition("p")
	nilMeta.UnsetPartition()
	nilMeta.NormalizePartition()
	require.Equal(t, DefaultPartitionName, nilMeta.PartitionOrDefault())
}

func TestEnterpriseMeta_PartitionHash(t *testing.T) {
	t.Parallel()
	hashOf := func(m EnterpriseMeta) string {
		h := sha256.New()
		m.AddToHash(h, false)
		return string(h.Sum(nil))
	}
	require.Equal(t, hashOf(EnterpriseMeta{}), hashOf(EnterpriseMeta{Partition: "default"}),
		"the default partition does not change the hash")
	require.NotEqual(t, hashOf(EnterpriseMeta{}), hashOf(EnterpriseMeta{Partition: "p"}))
	require.NotEqual(t, hashOf(EnterpriseMeta{Partition: "ab", Namespace: "c"}), hashOf(EnterpriseMeta{Partition: "a", Namespace: "bc"}),
		"the hash separates the partition from the namespace")
}

func TestEnterpriseMeta_RequireDefaultPartition(t *testing.T) {
	t.Parallel()
	require.NoError(t, (&EnterpriseMeta{}).RequireDefaultPartition())
	m := EnterpriseMeta{Partition: "Default"}
	require.NoError(t, m.RequireDefaultPartition())
	require.Empty(t, m.Partition, "the check gives the partition its normal form")
	require.ErrorIs(t, (&EnterpriseMeta{Partition: "p"}).RequireDefaultPartition(), ErrPartitionNotFound)
	require.ErrorIs(t, (&EnterpriseMeta{Partition: WildcardPartitionName}).RequireDefaultPartition(), ErrPartitionNotFound)
}
