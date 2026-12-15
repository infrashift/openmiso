// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

func TestNamespace_Verify(t *testing.T) {
	t.Parallel()
	require.NoError(t, DefaultNamespace().Verify())

	n := &Namespace{Name: "Team-1", Meta: map[string]string{"owner": "web"}}
	n.Normalize()
	require.Equal(t, "team-1", n.Name)
	require.NoError(t, n.Verify())

	require.ErrorIs(t, (&Namespace{Name: "a_b"}).Verify(), acl.ErrInvalidNamespaceName)
	require.ErrorIs(t, (&Namespace{Name: ""}).Verify(), acl.ErrInvalidNamespaceName)

	badMeta := &Namespace{Name: "a", Meta: map[string]string{"": "x"}}
	require.ErrorContains(t, badMeta.Verify(), "invalid namespace meta")

	badLink := &Namespace{Name: "a", ACLs: &NamespaceACLConfig{RoleDefaults: []ACLLink{{}}}}
	require.ErrorIs(t, badLink.Verify(), errEmptyACLLink)
	goodLink := &Namespace{Name: "a", ACLs: &NamespaceACLConfig{PolicyDefaults: []ACLLink{{Name: "p"}}}}
	require.NoError(t, goodLink.Verify())
}

func TestNamespace_Clone(t *testing.T) {
	t.Parallel()
	require.Nil(t, (*Namespace)(nil).Clone())

	at := time.Unix(100, 0)
	n := &Namespace{
		Name:      "a",
		Meta:      map[string]string{"k": "v"},
		DeletedAt: &at,
		ACLs:      &NamespaceACLConfig{PolicyDefaults: []ACLLink{{ID: "1"}}},
	}
	c := n.Clone()
	require.Equal(t, n, c)
	require.True(t, c.IsDeleted())

	c.Meta["k"] = "w"
	c.ACLs.PolicyDefaults[0].ID = "2"
	*c.DeletedAt = time.Unix(200, 0)
	require.Equal(t, "v", n.Meta["k"])
	require.Equal(t, "1", n.ACLs.PolicyDefaults[0].ID)
	require.Equal(t, at, *n.DeletedAt)
}

func TestEnterpriseMeta_MsgpackOfOldData(t *testing.T) {
	t.Parallel()
	// An object from before ADR-0024 has no Namespace key. It decodes into
	// the default namespace, and the default namespace encodes no key.
	old := struct{ Name string }{Name: "web"}
	buf, err := Encode(RegisterRequestType, &old)
	require.NoError(t, err)

	var got ServiceName
	require.NoError(t, Decode(buf[1:], &got))
	require.Equal(t, "web", got.Name)
	require.True(t, got.InDefaultNamespace())

	again, err := Encode(RegisterRequestType, &got)
	require.NoError(t, err)
	require.Equal(t, buf, again)
}
