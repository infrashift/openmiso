// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/structs"
)

func TestBindEnterpriseMeta_NamespaceRules(t *testing.T) {
	method := &structs.ACLAuthMethod{Name: "k8s", Type: "testing"}
	method.NamespaceRules = []*structs.ACLAuthMethodNamespaceRule{
		{Selector: `team == "payments"`, BindNamespace: "pay"},
		{Selector: `team != ""`, BindNamespace: "${ns}"},
	}
	identity := func(team, ns string) *authmethod.Identity {
		return &authmethod.Identity{
			SelectableFields: map[string]string{"team": team},
			ProjectedVars:    map[string]string{"ns": ns},
		}
	}

	got, err := bindEnterpriseMeta(method, identity("payments", "x"))
	require.NoError(t, err)
	require.Equal(t, "pay", got.NamespaceOrEmpty(), "the first rule that matches")

	got, err = bindEnterpriseMeta(method, identity("web", "Team-Web"))
	require.NoError(t, err)
	require.Equal(t, "team-web", got.NamespaceOrEmpty(), "the template value in lowercase")

	got, err = bindEnterpriseMeta(method, identity("", "x"))
	require.NoError(t, err)
	require.True(t, got.InDefaultNamespace(), "no match: the namespace of the auth method")

	_, err = bindEnterpriseMeta(method, identity("web", "bad_name"))
	require.ErrorIs(t, err, acl.ErrInvalidNamespaceName)

	// An auth method outside default does not use its namespace rules.
	method.EnterpriseMeta = acl.EnterpriseMeta{Namespace: "team-a"}
	got, err = bindEnterpriseMeta(method, identity("payments", "x"))
	require.NoError(t, err)
	require.Equal(t, "team-a", got.NamespaceOrEmpty())

	// The token stays in the partition of the auth method, with a namespace
	// rule and without one.
	method.EnterpriseMeta = acl.EnterpriseMeta{Partition: "p1"}
	for team, ns := range map[string]string{"payments": "pay", "": ""} {
		got, err = bindEnterpriseMeta(method, identity(team, "x"))
		require.NoError(t, err)
		require.Equal(t, "p1", got.PartitionOrEmpty())
		require.Equal(t, ns, got.NamespaceOrEmpty())
	}
}

func TestStore_AuthMethodNamespaceRulesOnlyInDefault(t *testing.T) {
	store := testStateStore(t)
	require.NoError(t, store.NamespaceSet(1, &structs.Namespace{Name: "team-a"}))
	rules := []*structs.ACLAuthMethodNamespaceRule{{BindNamespace: "team-a"}}

	inDefault := &structs.ACLAuthMethod{Name: "m", Type: "testing"}
	inDefault.NamespaceRules = rules
	require.NoError(t, store.ACLAuthMethodSet(2, inDefault))

	inTeamA := &structs.ACLAuthMethod{Name: "m", Type: "testing", EnterpriseMeta: acl.EnterpriseMeta{Namespace: "team-a"}}
	inTeamA.NamespaceRules = rules
	err := store.ACLAuthMethodSet(3, inTeamA)
	require.ErrorContains(t, err, "only an auth method in the namespace default can have namespace rules")
}
