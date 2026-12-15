// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func TestACLResolver_NamespaceDefaults(t *testing.T) {
	t.Parallel()
	teamA := acl.EnterpriseMeta{Namespace: "team-a"}
	const (
		ownPolicyID     = "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a01"
		defaultPolicyID = "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a02"
		rolePolicyID    = "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a03"
		roleID          = "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a04"
		secret          = "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a05"
	)
	ns := &structs.Namespace{
		Name: "team-a",
		ACLs: &structs.NamespaceACLConfig{
			PolicyDefaults: []structs.ACLLink{{ID: defaultPolicyID}},
			RoleDefaults:   []structs.ACLLink{{ID: roleID}},
		},
	}
	delegate := &ACLResolverTestDelegate{
		enabled:       true,
		datacenter:    "dc1",
		localTokens:   true,
		localPolicies: true,
		localRoles:    true,
		namespaces:    map[string]*structs.Namespace{"team-a": ns},
		testTokens: map[string]*structs.ACLToken{secret: {
			AccessorID:     "6c1f2a6e-0b6f-4c58-a6d5-2b1d0f1e7a06",
			SecretID:       secret,
			Policies:       []structs.ACLTokenPolicyLink{{ID: ownPolicyID}},
			EnterpriseMeta: teamA,
		}},
		testPolicies: map[string]*structs.ACLPolicy{
			ownPolicyID:     {ID: ownPolicyID, Name: "own", Rules: `key_prefix: "own/": policy: "write"`, EnterpriseMeta: teamA},
			defaultPolicyID: {ID: defaultPolicyID, Name: "svc", Rules: `service_prefix: "": policy: "read"`, EnterpriseMeta: teamA},
			rolePolicyID:    {ID: rolePolicyID, Name: "role-kv", Rules: `key_prefix: "role/": policy: "read"`, EnterpriseMeta: teamA},
		},
		testRoles: map[string]*structs.ACLRole{roleID: {
			ID: roleID, Name: "r", Policies: []structs.ACLRolePolicyLink{{ID: rolePolicyID}}, EnterpriseMeta: teamA,
		}},
	}
	r := newTestACLResolver(t, delegate, nil)
	ctxA := &acl.AuthorizerContext{Namespace: "team-a"}

	authz, err := r.ResolveToken(secret)
	require.NoError(t, err)
	require.Equal(t, acl.Allow, authz.KeyWrite("own/x", ctxA), "the policy of the token")
	require.Equal(t, acl.Allow, authz.ServiceRead("web", ctxA), "the policy default of the namespace")
	require.Equal(t, acl.Allow, authz.KeyRead("role/x", ctxA), "the role default of the namespace")
	require.Equal(t, acl.Deny, authz.KeyWrite("own/x", nil), "no access in default")
	require.Equal(t, acl.Deny, authz.ServiceRead("web", nil), "the defaults apply only in the namespace")

	// A change of the defaults applies at the next resolve.
	ns.ACLs.PolicyDefaults = nil
	authz, err = r.ResolveToken(secret)
	require.NoError(t, err)
	require.Equal(t, acl.Deny, authz.ServiceRead("web", ctxA))
	require.Equal(t, acl.Allow, authz.KeyRead("role/x", ctxA))
}
