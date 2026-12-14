// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package acl contains the "miso acl" command and the helpers of its
// subcommands.
package acl

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso acl" command.
type cmd struct{}

// Run shows the help.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const synopsis = "Interact with OpenMiso's ACLs"

const help = `
Usage: miso acl <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso's ACLs.
  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Bootstrap ACLs:

      $ miso acl bootstrap

  List all ACL tokens:

      $ miso acl token list

  Create a new ACL policy:

      $ miso acl policy create -name "new-policy" \
                                 -description "This is an example policy" \
                                 -datacenter "dc1" \
                                 -datacenter "dc2" \
                                 -rules @rules.cue

  Set the default agent token:

      $ miso acl set-agent-token default 0bc6bc46-f25e-4262-b2d9-ffbe1d96be6f

  For more examples, ask for subcommand help or view the documentation.
`
