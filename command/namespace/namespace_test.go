// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package namespace_test

import (
	"encoding/json"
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

	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")
	addr := "-http-addr=" + a.HTTPAddr()

	ui := cli.NewMockUi()
	code, _, errOut := runCommand(nsupsert.NewCreate(ui), ui, addr)
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "Missing the required -name flag")

	ui = cli.NewMockUi()
	code, out, errOut := runCommand(nsupsert.NewCreate(ui), ui, addr, "-name=team-a", "-description=Team A", "-meta=owner=ops")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "team-a")
	require.Contains(t, out, "Meta owner:")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, "-name=team-a", "-meta=tier=gold")
	require.Equal(t, 0, code, errOut)

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsread.New(ui), ui, addr, "-name=team-a", "-format=json")
	require.Equal(t, 0, code, errOut)
	var ns api.Namespace
	require.NoError(t, json.Unmarshal([]byte(out), &ns))
	require.Equal(t, "Team A", ns.Description, "an update keeps the fields without a flag")
	require.Equal(t, map[string]string{"owner": "ops", "tier": "gold"}, ns.Meta)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsupsert.NewUpdate(ui), ui, addr, "-name=missing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nslist.New(ui), ui, addr)
	require.Equal(t, 0, code, errOut)
	require.Equal(t, 2, strings.Count(out, "Name:"))

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsdelete.New(ui), ui, addr, "-name=team-a")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "delete request")

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(nsread.New(ui), ui, addr, "-name=team-a")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "Deleted at:")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(nsread.New(ui), ui, addr, "-name=nothing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")
}
