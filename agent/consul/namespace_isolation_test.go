// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/testrpc"
)

// isolationRules give a token in the default namespace broad access in
// team-a only.
const isolationRules = `
namespace: "team-a": {
	acl: "write"
	key_prefix: "": policy: "write"
	session_prefix: "": policy: "write"
	node_prefix: "": policy: "read"
	service_prefix: "": {
		policy:     "write"
		intentions: "write"
	}
}
`

// deniedOrEmpty checks that a read in another namespace failed with a
// permission error, or gave no objects.
func deniedOrEmpty(t *testing.T, err error, count int, what string) {
	t.Helper()
	if err != nil {
		require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), what)
		return
	}
	require.Zero(t, count, what)
}

// isolationFixture holds the server, the RPC client and the two tokens of
// TestNamespaceIsolation.
type isolationFixture struct {
	srv   *Server
	codec rpc.ClientCodec
	root  string
	teamA string
}

func newIsolationFixture(t *testing.T) *isolationFixture {
	t.Helper()
	_, srv, codec := testACLServerWithConfig(t, func(c *Config) {
		c.ACLResolverSettings.ACLDefaultPolicy = "deny"
	}, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken
	for _, name := range []string{"team-a", "team-b"} {
		_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: name})
		require.NoError(t, err)
	}
	token, err := upsertTestTokenWithPolicyRules(codec, root, "dc1", isolationRules)
	require.NoError(t, err)
	return &isolationFixture{srv: srv, codec: codec, root: root, teamA: token.SecretID}
}

func (f *isolationFixture) call(method string, args, reply interface{}) error {
	return msgpackrpc.CallWithCodec(f.codec, method, args, reply)
}

// TestNamespaceIsolation checks each table in a namespace: a token with
// access to team-a cannot read or write the objects of team-b (ADR-0024 end
// conditions).
func TestNamespaceIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f := newIsolationFixture(t)
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	teamB := structs.NewEnterpriseMetaInDefaultPartition("team-b")

	for _, entMeta := range []acl.EnterpriseMeta{teamA, teamB} {
		reg := structs.RegisterRequest{
			Datacenter: "dc1", Node: "node1", Address: "198.18.0.1",
			Service:      &structs.NodeService{ID: "web", Service: "web", Port: 80, EnterpriseMeta: entMeta},
			Check:        &structs.HealthCheck{CheckID: "web-check", Name: "web-check", ServiceID: "web", EnterpriseMeta: entMeta},
			WriteRequest: structs.WriteRequest{Token: f.root},
		}
		var ignored struct{}
		require.NoError(t, f.call("Catalog.Register", &reg, &ignored))
		require.NoError(t, testKVSet(f.codec, f.root, entMeta.NamespaceOrDefault(), "app/key"))
		sess := structs.SessionRequest{
			Datacenter: "dc1", Op: structs.SessionCreate,
			Session:      structs.Session{Node: "node1", EnterpriseMeta: entMeta},
			WriteRequest: structs.WriteRequest{Token: f.root},
		}
		var sessionID string
		require.NoError(t, f.call("Session.Apply", &sess, &sessionID))
		entry := structs.ConfigEntryRequest{
			Datacenter:   "dc1",
			Entry:        &structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "web", Protocol: "http", EnterpriseMeta: entMeta},
			WriteRequest: structs.WriteRequest{Token: f.root},
		}
		var ok bool
		require.NoError(t, f.call("ConfigEntry.Apply", &entry, &ok))
	}

	t.Run("catalog and health", func(t *testing.T) { f.checkCatalog(t, teamA, teamB) })
	t.Run("kv", func(t *testing.T) { f.checkKV(t) })
	t.Run("sessions", func(t *testing.T) { f.checkSessions(t, teamA, teamB) })
	t.Run("config entries and intentions", func(t *testing.T) { f.checkConfigEntries(t, teamA, teamB) })
	t.Run("acl", func(t *testing.T) { f.checkACL(t, teamA, teamB) })
}

func (f *isolationFixture) checkCatalog(t *testing.T, teamA, teamB acl.EnterpriseMeta) {
	read := func(entMeta acl.EnterpriseMeta) (int, error) {
		args := structs.ServiceSpecificRequest{
			Datacenter: "dc1", ServiceName: "web", EnterpriseMeta: entMeta,
			QueryOptions: structs.QueryOptions{Token: f.teamA},
		}
		var out structs.IndexedCheckServiceNodes
		err := f.call("Health.ServiceNodes", &args, &out)
		return len(out.Nodes), err
	}
	n, err := read(teamA)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = read(teamB)
	deniedOrEmpty(t, err, n, "a team-a token reads no service of team-b")

	reg := structs.RegisterRequest{
		Datacenter: "dc1", Node: "node1", Address: "198.18.0.1", SkipNodeUpdate: true,
		Service:      &structs.NodeService{ID: "api", Service: "api", Port: 81, EnterpriseMeta: teamB},
		WriteRequest: structs.WriteRequest{Token: f.teamA},
	}
	var ignored struct{}
	require.ErrorContains(t, f.call("Catalog.Register", &reg, &ignored), acl.ErrPermissionDenied.Error())
}

func (f *isolationFixture) checkKV(t *testing.T) {
	get := func(ns string) (int, error) {
		args := structs.KeyRequest{
			Datacenter: "dc1", Key: "app/key", EnterpriseMeta: structs.NewEnterpriseMetaInDefaultPartition(ns),
			QueryOptions: structs.QueryOptions{Token: f.teamA},
		}
		var out structs.IndexedDirEntries
		err := f.call("KVS.Get", &args, &out)
		return len(out.Entries), err
	}
	n, err := get("team-a")
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = get("team-b")
	deniedOrEmpty(t, err, n, "a team-a token reads no key of team-b")
	require.NoError(t, testKVSet(f.codec, f.teamA, "team-a", "app/new"))
	require.ErrorContains(t, testKVSet(f.codec, f.teamA, "team-b", "app/new"), acl.ErrPermissionDenied.Error())
}

func (f *isolationFixture) checkSessions(t *testing.T, teamA, teamB acl.EnterpriseMeta) {
	list := func(entMeta acl.EnterpriseMeta) (int, error) {
		args := structs.DCSpecificRequest{Datacenter: "dc1", EnterpriseMeta: entMeta, QueryOptions: structs.QueryOptions{Token: f.teamA}}
		var out structs.IndexedSessions
		err := f.call("Session.List", &args, &out)
		return len(out.Sessions), err
	}
	n, err := list(teamA)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	n, err = list(teamB)
	deniedOrEmpty(t, err, n, "a team-a token reads no session of team-b")
}

func (f *isolationFixture) checkConfigEntries(t *testing.T, teamA, teamB acl.EnterpriseMeta) {
	get := func(entMeta acl.EnterpriseMeta) error {
		args := structs.ConfigEntryQuery{
			Datacenter: "dc1", Kind: structs.ServiceDefaults, Name: "web", EnterpriseMeta: entMeta,
			QueryOptions: structs.QueryOptions{Token: f.teamA},
		}
		var out structs.ConfigEntryResponse
		return f.call("ConfigEntry.Get", &args, &out)
	}
	require.NoError(t, get(teamA))
	require.ErrorContains(t, get(teamB), acl.ErrPermissionDenied.Error())

	apply := func(entMeta acl.EnterpriseMeta) error {
		args := structs.ConfigEntryRequest{
			Datacenter: "dc1",
			Entry: &structs.ServiceIntentionsConfigEntry{
				Kind: structs.ServiceIntentions, Name: "web", EnterpriseMeta: entMeta,
				Sources: []*structs.SourceIntention{{Name: "api", Namespace: entMeta.NamespaceOrDefault(), Action: structs.IntentionActionAllow}},
			},
			WriteRequest: structs.WriteRequest{Token: f.teamA},
		}
		var ok bool
		return f.call("ConfigEntry.Apply", &args, &ok)
	}
	require.NoError(t, apply(teamA))
	require.ErrorContains(t, apply(teamB), acl.ErrPermissionDenied.Error())
}

func (f *isolationFixture) checkACL(t *testing.T, teamA, teamB acl.EnterpriseMeta) {
	set := func(entMeta acl.EnterpriseMeta, name string) error {
		args := structs.ACLPolicySetRequest{
			Datacenter:   "dc1",
			Policy:       structs.ACLPolicy{Name: name, Rules: `key_prefix: "": policy: "read"`, EnterpriseMeta: entMeta},
			WriteRequest: structs.WriteRequest{Token: f.teamA},
		}
		var out structs.ACLPolicy
		return f.call("ACL.PolicySet", &args, &out)
	}
	require.NoError(t, set(teamA, "a-read"))
	require.ErrorContains(t, set(teamB, "b-read"), acl.ErrPermissionDenied.Error())

	list := func(entMeta acl.EnterpriseMeta) (int, error) {
		args := structs.ACLPolicyListRequest{Datacenter: "dc1", EnterpriseMeta: entMeta, QueryOptions: structs.QueryOptions{Token: f.teamA}}
		var out structs.ACLPolicyListResponse
		err := f.call("ACL.PolicyList", &args, &out)
		return len(out.Policies), err
	}
	n, err := list(teamA)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = f.rootPolicy(teamB)
	require.NoError(t, err)
	n, err = list(teamB)
	deniedOrEmpty(t, err, n, "a team-a token reads no policy of team-b")
}

// rootPolicy makes a policy in the namespace of entMeta with the root
// token, so that the namespace has a policy to hide.
func (f *isolationFixture) rootPolicy(entMeta acl.EnterpriseMeta) (*structs.ACLPolicy, error) {
	args := structs.ACLPolicySetRequest{
		Datacenter:   "dc1",
		Policy:       structs.ACLPolicy{Name: "root-b", Rules: `key_prefix: "": policy: "read"`, EnterpriseMeta: entMeta},
		WriteRequest: structs.WriteRequest{Token: f.root},
	}
	var out structs.ACLPolicy
	return &out, f.call("ACL.PolicySet", &args, &out)
}
