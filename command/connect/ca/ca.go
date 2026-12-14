// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package ca contains the "miso connect ca" command. Its subcommands read and change the configuration of the certificate authority.
package ca

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso connect ca" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso connect ca" command.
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

const synopsis = "Interact with the OpenMiso Connect Certificate Authority (CA)"

const help = `
Usage: miso connect ca <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso Connect's 
  Certificate Authority (CA).

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Get the configuration:

      $ miso connect ca get-config

  Update the configuration:

      $ miso connect ca set-config -config-file ca.json

  For more examples, ask for subcommand help or view the documentation.
`
