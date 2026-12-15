// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package partition_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/partition"
	apdelete "github.com/infrashift/openmiso/command/partition/delete"
	aplist "github.com/infrashift/openmiso/command/partition/list"
	apread "github.com/infrashift/openmiso/command/partition/read"
	apupsert "github.com/infrashift/openmiso/command/partition/upsert"
	apwrite "github.com/infrashift/openmiso/command/partition/write"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

func TestPartitionCommands_noTabs(t *testing.T) {
	t.Parallel()
	ui := cli.NewMockUi()
	helps := []string{
		partition.New().Help(),
		apupsert.NewCreate(ui).Help(),
		apupsert.NewUpdate(ui).Help(),
		apread.New(ui).Help(),
		aplist.New(ui).Help(),
		apdelete.New(ui).Help(),
		apwrite.New(ui).Help(),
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

func TestPartitionCommands(t *testing.T) {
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
	code, _, errOut := runCommand(apupsert.NewCreate(ui), ui, addr, auth)
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "Missing the required -name flag")

	ui = cli.NewMockUi()
	code, out, errOut := runCommand(apupsert.NewCreate(ui), ui, addr, auth, "-name=tenant-a", "-description=Tenant A")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "tenant-a")
	require.Contains(t, out, "Disable gossip:  false")

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(apupsert.NewUpdate(ui), ui, addr, auth, "-name=tenant-a", "-disable-gossip")
	require.Equal(t, 0, code, errOut)

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(apread.New(ui), ui, addr, auth, "-name=tenant-a", "-format=json")
	require.Equal(t, 0, code, errOut)
	var p api.Partition
	require.NoError(t, json.Unmarshal([]byte(out), &p))
	require.Equal(t, "Tenant A", p.Description, "an update keeps the fields without a flag")
	require.True(t, p.DisableGossip)

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(apupsert.NewUpdate(ui), ui, addr, auth, "-name=missing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")

	file := filepath.Join(t.TempDir(), "tenant-b.cue")
	require.NoError(t, os.WriteFile(file, []byte(`
name:           "tenant-b"
description:    "Tenant B"
disable_gossip: true
`), 0o600))
	ui = cli.NewMockUi()
	code, _, errOut = runCommand(apwrite.New(ui), ui, addr, auth, file)
	require.Equal(t, 0, code, errOut)
	written, _, err := a.Client().Partitions().Read(context.Background(), "tenant-b", &api.QueryOptions{Token: "root"})
	require.NoError(t, err)
	require.Equal(t, "Tenant B", written.Description)
	require.True(t, written.DisableGossip)

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(aplist.New(ui), ui, addr, auth)
	require.Equal(t, 0, code, errOut)
	require.Equal(t, 3, strings.Count(out, "Name:"), "the list has default, tenant-a and tenant-b")

	ui = cli.NewMockUi()
	code, out, errOut = runCommand(apdelete.New(ui), ui, addr, auth, "-name=tenant-a")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "delete request")

	retry.Run(t, func(r *retry.R) {
		readUI := cli.NewMockUi()
		readCode, _, readErr := runCommand(apread.New(readUI), readUI, addr, auth, "-name=tenant-a")
		require.Equal(r, 1, readCode)
		require.Contains(r, readErr, "does not exist", "the leader deletes the partition")
	})

	ui = cli.NewMockUi()
	code, _, errOut = runCommand(apread.New(ui), ui, addr, auth, "-name=nothing")
	require.Equal(t, 1, code)
	require.Contains(t, errOut, "does not exist")
}
