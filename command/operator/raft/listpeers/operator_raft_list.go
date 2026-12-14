// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package listpeers contains the "miso operator raft list-peers" command. It
// shows the current Raft peer configuration as a table.
package listpeers

import (
	"errors"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/ryanuber/columnize"
)

// New returns the "miso operator raft list-peers" command. It writes its
// output to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso operator raft list-peers" command.
type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the Raft peers as a table. It returns 0 on success and 1 on an
// error.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		c.UI.Error(fmt.Sprintf("Failed to parse args: %v", err))
		return 1
	}

	// Set up a client.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	// Fetch the current configuration.
	q := &api.QueryOptions{
		AllowStale: c.http.Stale(),
	}
	reply, err := client.Operator().RaftGetConfiguration(q)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error getting peers: Failed to retrieve raft configuration: %v", err))
		return 1
	}

	c.UI.Output(formatPeers(reply.Servers))
	return 0
}

// formatPeers returns the servers as a table.
func formatPeers(servers []*api.RaftServer) string {
	leaderLastCommitIndex := uint64(0)
	for _, s := range servers {
		if s.Leader {
			leaderLastCommitIndex = s.LastIndex
		}
	}

	// Format it as a nice table.
	result := make([]string, 0, len(servers)+1)
	result = append(result, "Node\x1fID\x1fAddress\x1fState\x1fVoter\x1fRaftProtocol\x1fCommit Index\x1fTrails Leader By")
	for _, s := range servers {
		raftProtocol := s.ProtocolVersion
		if raftProtocol == "" {
			raftProtocol = "<=1"
		}
		state := "follower"
		if s.Leader {
			state = "leader"
		}

		result = append(result, fmt.Sprintf("%s\x1f%s\x1f%s\x1f%s\x1f%v\x1f%s\x1f%v\x1f%s",
			s.Node, s.ID, s.Address, state, s.Voter, raftProtocol, s.LastIndex,
			trailsLeaderByText(s, leaderLastCommitIndex)))
	}

	return columnize.Format(result, &columnize.Config{Delim: string([]byte{0x1f})})
}

// trailsLeaderByText returns the number of commits that s trails the leader
// by, as text. The servers send their last index at different times. So a
// follower can show a higher index than the leader. Then the result is 0 and
// not an unsigned underflow.
func trailsLeaderByText(s *api.RaftServer, leaderLastCommitIndex uint64) string {
	if s.Leader {
		return "-"
	}

	trailsLeaderBy := uint64(0)
	if leaderLastCommitIndex > s.LastIndex {
		trailsLeaderBy = leaderLastCommitIndex - s.LastIndex
	}
	if trailsLeaderBy == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", trailsLeaderBy)
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Display the current Raft peer configuration"
	help     = `
Usage: miso operator raft list-peers [options]

  Displays the current Raft peer configuration.
`
)
