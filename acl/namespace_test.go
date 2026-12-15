// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateNamespaceName(t *testing.T) {
	t.Parallel()
	good := []string{"a", "team-1", "0", "a0-b1", strings.Repeat("a", MaxNamespaceNameLength)}
	for _, name := range good {
		require.NoError(t, ValidateNamespaceName(name), name)
	}
	bad := []string{"", "-a", "a-", "Team", "a_b", "a.b", "*", "a b", strings.Repeat("a", MaxNamespaceNameLength+1)}
	for _, name := range bad {
		require.ErrorIs(t, ValidateNamespaceName(name), ErrInvalidNamespaceName, name)
	}
}

func TestNormalizeNamespace(t *testing.T) {
	t.Parallel()
	require.Empty(t, NormalizeNamespace(""))
	require.Empty(t, NormalizeNamespace("default"))
	require.Empty(t, NormalizeNamespace("Default"))
	require.Equal(t, "team-1", NormalizeNamespace("Team-1"))
	require.Equal(t, WildcardName, NormalizeNamespace(WildcardName))
}

func TestEnterpriseMeta_Namespace(t *testing.T) {
	t.Parallel()
	def := EnterpriseMeta{}
	named := EnterpriseMeta{Namespace: "Team-1"}
	wild := EnterpriseMeta{Namespace: WildcardName}

	require.Equal(t, DefaultNamespaceName, def.NamespaceOrDefault())
	require.Empty(t, def.NamespaceOrEmpty())
	require.True(t, def.InDefaultNamespace())
	require.True(t, (&EnterpriseMeta{Namespace: "DEFAULT"}).InDefaultNamespace())
	require.False(t, named.InDefaultNamespace())
	require.Equal(t, "team-1", named.NamespaceOrEmpty())

	require.True(t, def.IsSame(&EnterpriseMeta{Namespace: "default"}))
	require.True(t, named.IsSame(&EnterpriseMeta{Namespace: "team-1"}))
	require.False(t, def.IsSame(&named))
	require.True(t, wild.Matches(&named))
	require.True(t, named.Matches(&wild))
	require.False(t, def.Matches(&named))
	require.True(t, def.LessThan(&named))
	require.False(t, named.LessThan(&def))
	require.Equal(t, len("Team-1"), named.EstimateSize())
}

func TestEnterpriseMeta_Nil(t *testing.T) {
	t.Parallel()
	var m *EnterpriseMeta
	require.Equal(t, DefaultNamespaceName, m.NamespaceOrDefault())
	require.Empty(t, m.NamespaceOrEmpty())
	require.True(t, m.InDefaultNamespace())
	require.Zero(t, m.EstimateSize())
	require.True(t, m.IsSame(&EnterpriseMeta{}))
	require.True(t, (&EnterpriseMeta{}).Matches(m))
	require.False(t, m.LessThan(nil))
	m.Normalize()
	m.Merge(&EnterpriseMeta{Namespace: "a"})
	m.AddToHash(sha256.New(), false)
}

func TestEnterpriseMeta_Merge(t *testing.T) {
	t.Parallel()
	m := EnterpriseMeta{}
	m.Merge(&EnterpriseMeta{Namespace: "a"})
	require.Equal(t, "a", m.Namespace)
	m.Merge(&EnterpriseMeta{Namespace: "b"})
	require.Equal(t, "a", m.Namespace, "merge keeps a namespace that m has")
	m.Merge(nil)
	require.Equal(t, "a", m.Namespace)

	w := EnterpriseMeta{}
	w.MergeNoWildcard(&EnterpriseMeta{Namespace: WildcardName})
	require.Empty(t, w.Namespace)
	w.MergeNoWildcard(&EnterpriseMeta{Namespace: "c"})
	require.Equal(t, "c", w.Namespace)
}

func TestEnterpriseMeta_AddToHash(t *testing.T) {
	t.Parallel()
	sum := func(m EnterpriseMeta) []byte {
		h := sha256.New()
		m.AddToHash(h, false)
		return h.Sum(nil)
	}
	empty := sha256.Sum256(nil)
	require.Equal(t, empty[:], sum(EnterpriseMeta{}), "the default namespace adds nothing")
	require.Equal(t, empty[:], sum(EnterpriseMeta{Namespace: "default"}))
	require.NotEqual(t, empty[:], sum(EnterpriseMeta{Namespace: "team-1"}))
}

func TestEnterpriseMeta_RequireDefaultOrWildcardNamespace(t *testing.T) {
	t.Parallel()
	var nilMeta *EnterpriseMeta
	require.NoError(t, nilMeta.RequireDefaultOrWildcardNamespace())

	m := EnterpriseMeta{Namespace: "Default"}
	require.NoError(t, m.RequireDefaultOrWildcardNamespace())
	require.Empty(t, m.Namespace, "the check gives the name its normal form")

	other := EnterpriseMeta{Namespace: "team-1"}
	require.ErrorIs(t, other.RequireDefaultOrWildcardNamespace(), ErrNamespaceNotFound)
	wild := EnterpriseMeta{Namespace: WildcardName}
	require.NoError(t, wild.RequireDefaultOrWildcardNamespace())
}

func TestWildcardHelpers(t *testing.T) {
	t.Parallel()
	require.Equal(t, WildcardName, WildcardEnterpriseMeta().Namespace)
	m := EnterpriseMeta{Namespace: "team-1"}
	w := m.WithWildcardNamespace()
	require.Equal(t, WildcardName, w.Namespace)
	require.Equal(t, "team-1", m.Namespace, "the copy does not change m")
}
