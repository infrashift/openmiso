// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package autopilot contains the "miso operator autopilot" command. Its subcommands read and change the Autopilot configuration.
package autopilot

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso operator autopilot" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso operator autopilot" command.
type cmd struct{}

// Run shows the help.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const (
	synopsis = "Provides tools for modifying Autopilot configuration"
	help     = `
Usage: miso operator autopilot <subcommand> [options]

  The Autopilot operator command is used to interact with OpenMiso's Autopilot
  subsystem. The command can be used to view or modify the current configuration.
`
)
