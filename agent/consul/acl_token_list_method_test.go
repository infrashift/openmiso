// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod/testauth"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/testrpc"
)

// testMethodLogin makes the auth method name in the partition and the
// namespace of entMeta, and logs in with it. It gives the new token.
func testMethodLogin(t *testing.T, codec rpc.ClientCodec, name string, entMeta acl.EnterpriseMeta, nsRules []*structs.ACLAuthMethodNamespaceRule) *structs.ACLToken {
	t.Helper()
	root := TestDefaultInitialManagementToken
	write := structs.WriteRequest{Token: root}
	session := testauth.StartSession()
	t.Cleanup(func() { testauth.ResetSession(session) })
	testauth.InstallSessionToken(session, "jwt-web", "team-a", "web", "abc123")

	set := structs.ACLAuthMethodSetRequest{Datacenter: "dc1", WriteRequest: write}
	set.AuthMethod.Name = name
	set.AuthMethod.Type = "testing"
	set.AuthMethod.Config = map[string]any{"SessionID": session}
	set.AuthMethod.NamespaceRules = nsRules
	set.AuthMethod.EnterpriseMeta = entMeta
	var method structs.ACLAuthMethod
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.AuthMethodSet", &set, &method))
	var rule structs.ACLBindingRule
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.BindingRuleSet", &structs.ACLBindingRuleSetRequest{
		Datacenter: "dc1",
		BindingRule: structs.ACLBindingRule{
			AuthMethod: name, BindType: structs.BindingRuleBindTypeService, BindName: "web", EnterpriseMeta: entMeta,
		},
		WriteRequest: write,
	}, &rule))
	var token structs.ACLToken
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.Login", &structs.ACLLoginRequest{
		Datacenter: "dc1",
		Auth:       &structs.ACLLoginParams{AuthMethod: name, BearerToken: "jwt-web", EnterpriseMeta: entMeta},
	}, &token))
	return &token
}

// testTokensOfMethod gives the accessor IDs that the list of the tokens of
// the auth method name has. methodNS is the parameter "authmethod-ns".
func testTokensOfMethod(t *testing.T, codec rpc.ClientCodec, name, methodNS string, entMeta acl.EnterpriseMeta) []string {
	t.Helper()
	root := TestDefaultInitialManagementToken
	args := structs.ACLTokenListRequest{
		Datacenter: "dc1", IncludeLocal: true, IncludeGlobal: true, AuthMethod: name,
		EnterpriseMeta: entMeta, QueryOptions: structs.QueryOptions{Token: root},
	}
	args.AuthMethodNamespace = methodNS
	var out structs.ACLTokenListResponse
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.TokenList", &args, &out))
	ids := make([]string, 0, len(out.Tokens))
	for _, token := range out.Tokens {
		ids = append(ids, token.AccessorID)
	}
	return ids
}

// TestACLEndpoint_TokenListAuthMethodNamespace lists the tokens of an auth
// method in a namespace other than default. The auth method "shared" is in
// default and also in team-a, and each of the two made a token in team-a.
func TestACLEndpoint_TokenListAuthMethodNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	_, err := testNamespaceApply(codec, TestDefaultInitialManagementToken, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)

	inDefault := acl.EnterpriseMeta{Partition: "default", Namespace: "default"}
	inTeamA := acl.EnterpriseMeta{Partition: "default", Namespace: "team-a"}
	inAll := acl.EnterpriseMeta{Partition: "default", Namespace: "*"}
	inEach := acl.EnterpriseMeta{Partition: "*", Namespace: "*"}
	toTeamA := []*structs.ACLAuthMethodNamespaceRule{{BindNamespace: "team-a"}}
	fromDefault := testMethodLogin(t, codec, "shared", inDefault, toTeamA)
	fromTeamA := testMethodLogin(t, codec, "shared", inTeamA, nil)
	longName := testMethodLogin(t, codec, "shared-2", inDefault, toTeamA)
	for _, token := range []*structs.ACLToken{fromDefault, fromTeamA, longName} {
		require.Equal(t, "team-a", token.NamespaceOrDefault())
	}
	both := []string{fromDefault.AccessorID, fromTeamA.AccessorID}

	for name, tc := range map[string]struct {
		methodNS string
		entMeta  acl.EnterpriseMeta
		want     []string
	}{
		"each method namespace":       {"", inTeamA, both},
		"method in default":           {"default", inTeamA, both[:1]},
		"method in team-a":            {"team-a", inTeamA, both[1:]},
		"method namespace not in use": {"team-b", inTeamA, nil},
		"tokens in default":           {"", inDefault, nil},
		"tokens in all namespaces":    {"", inAll, both},
		"all, method in default":      {"default", inAll, both[:1]},
		"all partitions":              {"", inEach, both},
		"all partitions, one method":  {"team-a", inEach, both[1:]},
	} {
		t.Run(name, func(t *testing.T) {
			require.ElementsMatch(t, tc.want, testTokensOfMethod(t, codec, "SHARED", tc.methodNS, tc.entMeta))
		})
	}
}

// TestACLEndpoint_AuthMethodTokensInPartition lists the tokens of an auth
// method in a partition other than default. Then it verifies that the delete
// of the auth method deletes them. The delete keeps the token of the auth
// method with the same name in the partition default.
func TestACLEndpoint_AuthMethodTokensInPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken
	_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err)

	inDefault := acl.EnterpriseMeta{Partition: "default", Namespace: "default"}
	inP1 := acl.EnterpriseMeta{Partition: "p1", Namespace: "default"}
	kept := testMethodLogin(t, codec, "shared", inDefault, nil)
	token := testMethodLogin(t, codec, "shared", inP1, nil)
	require.Equal(t, "p1", token.PartitionOrDefault(), "an auth method makes tokens only in its partition")
	only := testMethodLogin(t, codec, "only-in-p1", inP1, []*structs.ACLAuthMethodNamespaceRule{{BindNamespace: "default"}})
	require.Equal(t, "p1", only.PartitionOrDefault())
	t.Run("list", func(t *testing.T) {
		require.Equal(t, []string{token.AccessorID}, testTokensOfMethod(t, codec, "shared", "", inP1))
		require.Equal(t, []string{kept.AccessorID}, testTokensOfMethod(t, codec, "shared", "", inDefault))
	})

	var deleted bool
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.AuthMethodDelete", &structs.ACLAuthMethodDeleteRequest{
		Datacenter: "dc1", AuthMethodName: "shared", EnterpriseMeta: inP1, WriteRequest: structs.WriteRequest{Token: root},
	}, &deleted))
	_, gone, err := srv.fsm.State().ACLTokenGetByAccessor(nil, token.AccessorID, nil)
	require.NoError(t, err)
	require.Nil(t, gone, "the delete of the auth method deletes its tokens")
	_, still, err := srv.fsm.State().ACLTokenGetByAccessor(nil, kept.AccessorID, nil)
	require.NoError(t, err)
	require.NotNil(t, still)
}
