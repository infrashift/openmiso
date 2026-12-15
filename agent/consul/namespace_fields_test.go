// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/testrpc"
)

// TestNamespaceEndpoint_AllFields writes and reads each field of a namespace
// through the RPC endpoint (ADR-0024 end conditions).
func TestNamespaceEndpoint_AllFields(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	policy, err := upsertTestPolicyWithRules(codec, root, "dc1", `key_prefix: "": policy: "read"`)
	require.NoError(t, err)
	role, err := upsertTestRole(codec, root, "dc1")
	require.NoError(t, err)

	in := structs.Namespace{
		Name:        "team-a",
		Description: "team a",
		ACLs: &structs.NamespaceACLConfig{
			PolicyDefaults: []structs.ACLLink{{ID: policy.ID}},
			RoleDefaults:   []structs.ACLLink{{Name: role.Name}},
		},
		Meta: map[string]string{"owner": "platform"},
	}
	created, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &in)
	require.NoError(t, err)

	got := testNamespaceRead(t, codec, root, "team-a")
	require.NotNil(t, got)
	require.Equal(t, "team a", got.Description)
	require.Equal(t, []structs.ACLLink{{ID: policy.ID, Name: policy.Name}}, got.ACLs.PolicyDefaults, "the server fills the name of a link")
	require.Equal(t, []structs.ACLLink{{ID: role.ID, Name: role.Name}}, got.ACLs.RoleDefaults, "the server fills the ID of a link")
	require.Equal(t, map[string]string{"owner": "platform"}, got.Meta)
	require.Nil(t, got.DeletedAt)
	require.NotZero(t, got.CreateIndex)
	require.Equal(t, created.ModifyIndex, got.ModifyIndex)

	in.Description = "team a, changed"
	in.ACLs = nil
	in.Meta = map[string]string{"owner": "apps"}
	_, err = testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &in)
	require.NoError(t, err)
	changed := testNamespaceRead(t, codec, root, "team-a")
	require.Equal(t, "team a, changed", changed.Description)
	require.True(t, changed.ACLs == nil || (len(changed.ACLs.PolicyDefaults) == 0 && len(changed.ACLs.RoleDefaults) == 0), "an upsert replaces the ACL defaults")
	require.Equal(t, map[string]string{"owner": "apps"}, changed.Meta)
	require.Equal(t, got.CreateIndex, changed.CreateIndex)
	require.Greater(t, changed.ModifyIndex, got.ModifyIndex)

	reader, err := upsertTestTokenWithPolicyRules(codec, root, "dc1", `namespace: "team-a": policy: "read"`)
	require.NoError(t, err)
	require.Equal(t, "team a, changed", testNamespaceRead(t, codec, reader.SecretID, "team-a").Description,
		"a token with a read block of the namespace reads its definition")

	list := testNamespaceList(t, codec, root)
	names := make([]string, 0, len(list.Namespaces))
	for _, ns := range list.Namespaces {
		names = append(names, ns.Name)
	}
	require.ElementsMatch(t, []string{"default", "team-a"}, names)
}
