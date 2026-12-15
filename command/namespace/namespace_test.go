// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package namespace_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/namespace"
	nsdelete "github.com/infrashift/openmiso/command/namespace/delete"
	nslist "github.com/infrashift/openmiso/command/namespace/list"
	nsread "github.com/infrashift/openmiso/command/namespace/read"
	nsupsert "github.com/infrashift/openmiso/command/namespace/upsert"
	nswrite "github.com/infrashift/openmiso/command/namespace/write"
	"github.com/infrashift/openmiso/testrpc"
)

func TestNamespaceCommands_noTabs(t *testing.T) {
	t.Parallel()
	ui := cli.NewMockUi()
	helps := []string{
		namespace.New().Help(),
		nsupsert.NewCreate(ui).Help(),
		nsupsert.NewUpdate(ui).Help(),
		nsread.New(ui).Help(),
		nslist.New(ui).Help(),
		nsdelete.New(ui).Help(),
		nswrite.New(ui).Help(),
	}
	for _, h := range helps {
		require.NotContains(t, h, "\t")
	}
}

// runCommand runs the command and gives the exit code, the output and the
// error output.
func runCommand(c cli.Command, ui *cli.MockUi, args ...string) (code int, out, errOut string) {
	code = c.Run(args)
	return code, ui.OutputWriter.String(), ui.ErrorWriter.String()
}

func TestNamespaceCommands(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := agent.NewTestAgent(t, agent.TestACLConfig(t))
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	addr := "-http-addr=" + a.HTTPAddr()
	auth := "-token=root"

	ui := cli.NewMockUi()
	code, _, errOut := runCommand(nsupsert.NewCreate(ui), ui, addr, auth, auth)
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "Missing the required -name flag")

	ui = cli.NewMockUi()
	code, out, errOut := runCommand(nsupsert.NewCreate(ui), ui, addr, auth, "-name=team-a", "-description=Team A", "-meta=owner=ops")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "team-a")
	require.Contains(t, out, "Meta owner:")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-a", "-meta=tier=gold", "-merge-meta")
	require.Equal(t, 0, code, errOut)

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsread.New(ui), ui, addr, auth, "-name=team-a", "-format=json")
	require.Equal(t, 0, code, errOut)
	var ns api.Namespace
	require.NoError(t, json.Unmarshal([]byte(out), &ns))
	require.Equal(t, "Team A", ns.Description, "an update keeps the fields without a flag")
	require.Equal(t, map[string]string{"owner": "ops", "tier": "gold"}, ns.Meta)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=missing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nslist.New(ui), ui, addr, auth, auth)
	require.Equal(t, 0, code, errOut)
	require.Equal(t, 2, strings.Count(out, "Name:"))

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsdelete.New(ui), ui, addr, auth, "-name=team-a")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "delete request")

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsread.New(ui), ui, addr, auth, "-name=team-a")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "Deleted at:")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsread.New(ui), ui, addr, auth, "-name=nothing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")

	testNamespaceWriteAndMerge(t, a, addr, auth)
}

func testNamespaceWriteAndMerge(t *testing.T, a *agent.TestAgent, addr, auth string) {
	t.Helper()
	client := a.Client()
	q := &api.WriteOptions{Token: "root"}
	policy, _, err := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "team-b-read", Rules: `key_prefix: "": policy: "read"`}, q)
	require.NoError(t, err)
	other, _, err := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "team-b-extra", Rules: `key_prefix: "x": policy: "read"`}, q)
	require.NoError(t, err)

	file := filepath.Join(t.TempDir(), "team-b.cue")
	require.NoError(t, os.WriteFile(file, []byte(`
name:        "team-b"
description: "Team B"
acls: policy_defaults: [{name: "team-b-read"}]
meta: owner: "ops"
`), 0o600))
	ui := cli.NewMockUi()
	code, _, errOut := runCommand(nswrite.New(ui), ui, addr, auth, file)
	require.Equal(t, 0, code, errOut)

	read := func() *api.Namespace {
		t.Helper()
		ns, _, readErr := client.Namespaces().Read("team-b", &api.QueryOptions{Token: "root"})
		require.NoError(t, readErr)
		require.NotNil(t, ns)
		return ns
	}
	ns := read()
	require.Equal(t, "Team B", ns.Description)
	require.Equal(t, policy.ID, ns.ACLs.PolicyDefaults[0].ID)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-b", "-meta=tier=gold")
	require.Equal(t, 0, code, errOut)
	require.Equal(t, map[string]string{"tier": "gold"}, read().Meta, "-meta replaces the metadata")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-b", "-meta=owner=ops", "-merge-meta")
	require.Equal(t, 0, code, errOut)
	require.Equal(t, map[string]string{"tier": "gold", "owner": "ops"}, read().Meta)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-b", "-default-policy-id="+other.ID, "-merge-acls")
	require.Equal(t, 0, code, errOut)
	require.Len(t, read().ACLs.PolicyDefaults, 2)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-b", "-default-policy-id="+other.ID)
	require.Equal(t, 0, code, errOut)
	defaults := read().ACLs.PolicyDefaults
	require.Len(t, defaults, 1, "without -merge-acls the flags replace the defaults")
	require.Equal(t, other.ID, defaults[0].ID)

	role, _, err := client.ACL().RoleCreate(&api.ACLRole{Name: "team-b-role", Policies: []*api.ACLRolePolicyLink{{ID: policy.ID}}}, q)
	require.NoError(t, err)
	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, auth, "-name=team-b", "-default-role-id="+role.ID, "-merge-acls")
	require.Equal(t, 0, code, errOut)
	acls := read().ACLs
	require.Len(t, acls.PolicyDefaults, 1, "-merge-acls keeps the policy defaults")
	require.Len(t, acls.RoleDefaults, 1)
	require.Equal(t, role.ID, acls.RoleDefaults[0].ID)
	require.Equal(t, "team-b-role", acls.RoleDefaults[0].Name)
}
