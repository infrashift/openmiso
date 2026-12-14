// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package cert holds the "miso tls cert" command.
package cert

import (
	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso tls cert" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso tls cert" command.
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

const synopsis = `Helpers for certificates`

const help = `
Usage: miso tls cert <subcommand> [options]

  This command has subcommands for interacting with certificates

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Create a certificate

    $ miso tls cert create -server
    ==> Saved dc1-server-miso-0.pem
    ==> Saved dc1-server-miso-0-key.pem

  Create a certificate with your own CA:

    $ miso tls cert create -server -ca my-ca.pem -key my-ca-key.pem
    ==> Saved dc1-server-miso-0.pem
    ==> Saved dc1-server-miso-0-key.pem

  For more examples, ask for subcommand help or view the documentation.
`
