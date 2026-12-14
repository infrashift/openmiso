// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package connect contains the "miso connect" command. Its subcommands manage the service mesh.
package connect

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso connect" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso connect" command.
type cmd struct{}

// Run shows the help.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const synopsis = "Interact with OpenMiso Connect"

const help = `
Usage: miso connect <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso Connect.

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Run the built-in Connect mTLS proxy

      $ miso connect proxy

  For more examples, ask for subcommand help or view the documentation.
`
