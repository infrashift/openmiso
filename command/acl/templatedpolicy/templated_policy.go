// SPDX-License-Identifier: MPL-2.0

// Package templatedpolicy contains the "miso acl templated-policy" command and
// the output formats of its subcommands.
package templatedpolicy

import (
	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl templated-policy" command. It only shows the help of
// its subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso acl templated-policy" command.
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

const synopsis = "Show OpenMiso's ACL templated policies"

const help = `
Usage: miso acl templated-policy <subcommand> [options] [args]

  This command has subcommands to show the built-in templates for ACL
  policies. A token, a role or a binding rule can use a template by name.

  List all templated policies:

      $ miso acl templated-policy list

  Read a templated policy:

      $ miso acl templated-policy read -name builtin/service

  Show the policy that a templated policy makes:

      $ miso acl templated-policy preview -name builtin/service -var name:api

  Create a token with a templated policy:

      $ miso acl token create -templated-policy builtin/service -var name:api

  For more examples, ask for subcommand help or view the documentation.
`
