// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package transferleader contains the "miso operator raft transfer-leader"
// command. It moves the Raft leadership to another server.
package transferleader

import (
	"errors"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso operator raft transfer-leader" command. It writes
// its output to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso operator raft transfer-leader" command.
type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string
	id    string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.http = &flags.HTTPFlags{}
	c.flags.StringVar(&c.id, "id", "",
		"The ID of the node to transfer leadership to.")
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run moves the Raft leadership to another server. It returns 0 on success
// and 1 on an error.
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

	// Transfer the leadership. Without -id, the server selects the new
	// leader.
	q := &api.QueryOptions{
		AllowStale: c.http.Stale(),
	}
	reply, err := client.Operator().RaftLeaderTransferToID(c.id, q)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error transferring leadership: Failed to transfer leadership %v", err))
		return 1
	}
	if !reply.Success {
		c.UI.Error("Error transferring leadership: Failed to transfer leadership")
		return 1
	}

	c.UI.Output("Success")
	return 0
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
	synopsis = "Transfer raft leadership to another node"
	help     = `
Usage: miso operator raft transfer-leader [options]

  Transfer raft leadership to another node.
`
)
