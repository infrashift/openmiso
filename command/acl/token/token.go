// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package token holds the "miso acl token" command. It also holds the output
// formatters that the token subcommands use.
package token

import (
	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl token" command. The command only shows its help.
func New() *cmd {
	return &cmd{}
}

type cmd struct{}

// Run shows the help, because the command has only subcommands.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

// Synopsis returns the short help text.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the full help text.
func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const synopsis = "Manage OpenMiso's ACL tokens"

const help = `
Usage: miso acl token <subcommand> [options] [args]

  This command has subcommands for managing OpenMiso ACL tokens.
  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Create a new ACL token:

      $ miso acl token create \
                                 -description "This is an example token" \
                                 -policy-id 06acc965
  List all tokens:

      $ miso acl token list

  Update a token:

      $ miso acl token update -accessor-id 986193 -description "WonderToken"

  Read a token with an accessor ID:

    $ miso acl token read -accessor-id 986193

  Delete a token

    $ miso acl token delete -accessor-id 986193

  For more examples, ask for subcommand help or view the documentation.
`
