// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package role holds the `miso acl role` command and the output formatter
// of the role commands.
package role

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the `miso acl role` command.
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

const synopsis = "Manage OpenMiso's ACL roles"

const help = `
Usage: miso acl role <subcommand> [options] [args]

  This command has subcommands for managing OpenMiso's ACL roles.
  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Create a new ACL role:

      $ miso acl role create -name "new-role" \
                               -description "This is an example role" \
                               -policy-id 06acc965
  List all roles:

      $ miso acl role list

  Update a role:

      $ miso acl role update -id abcd -name "other-role" -datacenter "dc1"

  Read a role:

    $ miso acl role read -id 0479e93e-091c-4475-9b06-79a004765c24

  Delete a role

    $ miso acl role delete -name "my-role"

  For more examples, ask for subcommand help or view the documentation.
`
