// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/testrpc"
)

// TestACLEndpoint_LoginNamespaceRule logs in with an auth method in the
// namespace default. Its namespace rule puts the token in team-a (ADR-0024).
// An update keeps the namespace of the auth method. So a delete of the auth
// method also deletes the token.
func TestACLEndpoint_LoginNamespaceRule(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken
	write := structs.WriteRequest{Token: root}

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	session := testauth.StartSession()
	t.Cleanup(func() { testauth.ResetSession(session) })
	testauth.InstallSessionToken(session, "jwt-web", "team-a", "web", "abc123")
	method, err := upsertTestCustomizedAuthMethod(codec, root, "dc1", func(m *structs.ACLAuthMethod) {
		m.Config = map[string]any{"SessionID": session}
		m.NamespaceRules = []*structs.ACLAuthMethodNamespaceRule{{BindNamespace: "${serviceaccount.namespace}"}}
	})
	require.NoError(t, err)
	_, err = upsertTestBindingRule(codec, root, "dc1", method.Name, "",
		structs.BindingRuleBindTypeService, "${serviceaccount.name}")
	require.NoError(t, err)

	var token structs.ACLToken
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.Login", &structs.ACLLoginRequest{
		Datacenter: "dc1",
		Auth:       &structs.ACLLoginParams{AuthMethod: method.Name, BearerToken: "jwt-web"},
	}, &token))
	require.Equal(t, "team-a", token.NamespaceOrDefault())
	require.Empty(t, token.AuthMethodNamespace)
	require.Len(t, token.ServiceIdentities, 1)
	require.Equal(t, "web", token.ServiceIdentities[0].ServiceName)

	// An update cannot change the namespace of the auth method.
	changed := token
	changed.Description = "changed"
	changed.AuthMethodNamespace = "team-a"
	var out structs.ACLToken
	update := &structs.ACLTokenSetRequest{Datacenter: "dc1", ACLToken: changed, WriteRequest: write}
	require.ErrorContains(t, msgpackrpc.CallWithCodec(codec, "ACL.TokenSet", update, &out), "cannot change AuthMethodNamespace")
	update.ACLToken.AuthMethodNamespace = "default"
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.TokenSet", update, &out))
	require.Equal(t, "changed", out.Description)

	var deleted bool
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.AuthMethodDelete", &structs.ACLAuthMethodDeleteRequest{
		Datacenter: "dc1", AuthMethodName: method.Name, WriteRequest: write,
	}, &deleted))
	_, gone, err := srv.fsm.State().ACLTokenGetByAccessor(nil, token.AccessorID, nil)
	require.NoError(t, err)
	require.Nil(t, gone)
}

// TestACLEndpoint_AuthMethodSetNamespaceRules verifies the checks of the
// namespace rules. The server refuses a rule without a bind namespace. It also
// refuses a selector that does not compile.
func TestACLEndpoint_AuthMethodSetNamespaceRules(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	cases := []struct {
		name    string
		rules   []*structs.ACLAuthMethodNamespaceRule
		wantErr string
	}{
		{
			name: "correct rules",
			rules: []*structs.ACLAuthMethodNamespaceRule{
				{Selector: `serviceaccount.namespace == "team-a"`, BindNamespace: "team-a"},
				{BindNamespace: "${serviceaccount.namespace}"},
			},
		},
		{
			name:    "no bind namespace",
			rules:   []*structs.ACLAuthMethodNamespaceRule{{Selector: `serviceaccount.name == "web"`}},
			wantErr: "namespace rule 1 has no BindNamespace",
		},
		{
			name:    "nil rule",
			rules:   []*structs.ACLAuthMethodNamespaceRule{{BindNamespace: "team-a"}, nil},
			wantErr: "namespace rule 2 has no BindNamespace",
		},
		{
			name:    "selector with an unknown field",
			rules:   []*structs.ACLAuthMethodNamespaceRule{{Selector: `nosuchfield == "x"`, BindNamespace: "team-a"}},
			wantErr: "the Selector of namespace rule 1 is not correct",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := upsertTestCustomizedAuthMethod(codec, root, "dc1", func(m *structs.ACLAuthMethod) {
				m.NamespaceRules = tc.rules
			})
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

// TestACLEndpoint_LoginMethodInNamespace logs in with an auth method in
// team-a. An update without the namespace of the auth method keeps it, so a
// delete of the auth method also deletes the token.
func TestACLEndpoint_LoginMethodInNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken
	write := structs.WriteRequest{Token: root}
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	session := testauth.StartSession()
	t.Cleanup(func() { testauth.ResetSession(session) })
	testauth.InstallSessionToken(session, "jwt-web", "default", "web", "abc123")
	method, err := upsertTestCustomizedAuthMethod(codec, root, "dc1", func(m *structs.ACLAuthMethod) {
		m.Config = map[string]any{"SessionID": session}
		m.EnterpriseMeta = teamA
	})
	require.NoError(t, err)
	var rule structs.ACLBindingRule
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.BindingRuleSet", &structs.ACLBindingRuleSetRequest{
		Datacenter: "dc1",
		BindingRule: structs.ACLBindingRule{
			AuthMethod: method.Name, BindType: structs.BindingRuleBindTypeService, BindName: "web", EnterpriseMeta: teamA,
		},
		WriteRequest: write,
	}, &rule))

	var token structs.ACLToken
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.Login", &structs.ACLLoginRequest{
		Datacenter: "dc1",
		Auth:       &structs.ACLLoginParams{AuthMethod: method.Name, BearerToken: "jwt-web", EnterpriseMeta: teamA},
	}, &token))
	require.Equal(t, "team-a", token.AuthMethodNamespace)

	token.AuthMethodNamespace = ""
	var out structs.ACLToken
	update := &structs.ACLTokenSetRequest{Datacenter: "dc1", ACLToken: token, WriteRequest: write}
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.TokenSet", update, &out))
	require.Equal(t, "team-a", out.AuthMethodNamespace)

	var deleted bool
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.AuthMethodDelete", &structs.ACLAuthMethodDeleteRequest{
		Datacenter: "dc1", AuthMethodName: method.Name, EnterpriseMeta: teamA, WriteRequest: write,
	}, &deleted))
	_, gone, err := srv.fsm.State().ACLTokenGetByAccessor(nil, token.AccessorID, nil)
	require.NoError(t, err)
	require.Nil(t, gone)
}
