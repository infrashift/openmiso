// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package listpeers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/stretchr/testify/require"
)

func TestOperatorRaftListPeersCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestOperatorRaftListPeersCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	expected := fmt.Sprintf("%s  %s  127.0.0.1:%d  leader  true   3             1             -",
		a.Config.NodeName, a.Config.NodeID, a.Config.ServerPort)

	// Test the list-peers subcommand directly
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{"-http-addr=" + a.HTTPAddr()}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}
	output := strings.TrimSpace(ui.OutputWriter.String())
	if !strings.Contains(output, expected) {
		t.Fatalf("bad: %q, %q", output, expected)
	}
}

func TestOperatorRaftListPeersCommand_verticalBar(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	nodeName := "name|with|bars"
	a := agent.NewTestAgent(t, `node_name: "`+nodeName+`"`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	ui := cli.NewMockUi()
	c := New(ui)
	c.flags.SetOutput(ui.ErrorWriter)

	args := []string{"-http-addr=" + a.HTTPAddr()}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad exit code: %d. %q", code, ui.ErrorWriter.String())
	}

	// Check for nodeName, because columnize must not split it.
	if !strings.Contains(ui.OutputWriter.String(), nodeName) {
		t.Fatalf("expected %q to contain %q", ui.OutputWriter.String(), nodeName)
	}
}

// TestOperatorRaftListPeersCommand_trailsLeaderBy checks the "Trails Leader By"
// column. A follower can show a higher index than the leader, because the
// servers send their last index at different times. Then the column shows
// 0 commits and not an unsigned underflow.
func TestOperatorRaftListPeersCommand_trailsLeaderBy(t *testing.T) {
	t.Parallel()

	servers := []*api.RaftServer{
		{ID: "id1", Node: "node1", Address: "10.0.0.1:8300", Leader: true, Voter: true, ProtocolVersion: "3", LastIndex: 10},
		{ID: "id2", Node: "node2", Address: "10.0.0.2:8300", Voter: true, ProtocolVersion: "3", LastIndex: 9},
		{ID: "id3", Node: "node3", Address: "10.0.0.3:8300", Voter: true, ProtocolVersion: "3", LastIndex: 12},
		{ID: "id4", Node: "node4", Address: "10.0.0.4:8300", Voter: false, LastIndex: 4},
	}

	expected := strings.Join([]string{
		"Node   ID   Address        State     Voter  RaftProtocol  Commit Index  Trails Leader By",
		"node1  id1  10.0.0.1:8300  leader    true   3             10            -",
		"node2  id2  10.0.0.2:8300  follower  true   3             9             1 commit",
		"node3  id3  10.0.0.3:8300  follower  true   3             12            0 commits",
		"node4  id4  10.0.0.4:8300  follower  false  <=1           4             6 commits",
	}, "\n")
	require.Equal(t, expected, formatPeers(servers))
}
