// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso operator autopilot state" command. It writes its
// output to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso operator autopilot state" command.
type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	format string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(
		&c.format,
		"format",
		PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(GetSupportedFormats(), "|")),
	)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the current Autopilot state in the format of the -format flag.
// It returns 0 on success and 1 on an error.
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

	// Fetch the current state.
	opts := &api.QueryOptions{
		AllowStale: c.http.Stale(),
	}
	state, err := client.Operator().AutopilotState(opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying Autopilot state: %s", err))
		return 1
	}

	// NewFormatter fails only for an unknown format.
	formatter, err := NewFormatter(c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Unknown format: %s", c.format))
		return 1
	}

	out, err := formatter.FormatState(state)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to format the Autopilot state: %v", err))
		return 1
	}

	if out != "" {
		c.UI.Info(out)
	}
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
	synopsis = "Display the current Autopilot state"
	help     = `
Usage: miso operator autopilot state [options]

  Displays the current Autopilot state.
`
)
