// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package intention holds the parent command of the intention commands and
// the helpers that the subcommands use.
package intention

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the parent command of the intention commands.
func New() *cmd {
	return &cmd{}
}

type cmd struct{}

func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const (
	synopsis = "Interact with Connect service intentions"
	help     = `
Usage: miso intention <subcommand> [options] [args]

  This command has subcommands for interacting with intentions. Intentions
  are permissions describing which services are allowed to communicate via
  Connect. Here are some simple examples, and more detailed examples are
  available in the subcommands or the documentation.

  Create an intention to allow "web" to talk to "db":

      $ miso intention create web db

  Test whether a "web" is allowed to connect to "db":

      $ miso intention check web db

  List all intentions:

      $ miso intention list

  Find all intentions for communicating to the "db" service:

      $ miso intention match db

  For more examples, ask for subcommand help or view the documentation.
`
)
