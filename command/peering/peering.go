// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package peering holds the "miso peering" command and the output formats
// of its subcommands.
package peering

import (
	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// The output formats of the peering subcommands.
const (
	// PeeringFormatJSON is the JSON output format.
	PeeringFormatJSON = "json"
	// PeeringFormatPretty is the text output format for persons.
	PeeringFormatPretty = "pretty"
)

// GetSupportedFormats returns the names of the output formats.
func GetSupportedFormats() []string {
	return []string{PeeringFormatJSON, PeeringFormatPretty}
}

// FormatIsValid returns true when f is the name of an output format.
func FormatIsValid(f string) bool {
	return f == PeeringFormatPretty || f == PeeringFormatJSON
}

// New returns the "miso peering" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso peering" command.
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

const synopsis = "Create and manage peering connections between OpenMiso clusters"

const help = `
Usage: miso peering <subcommand> [options] [args]

  This command has subcommands for interacting with Cluster Peering 
  connections. Here are some simple examples, and more detailed
  examples are available in the subcommands or the documentation.

  Generate a peering token:

    $ miso peering generate-token -name west-dc

  Establish a peering connection:

    $ miso peering establish -name east-dc -peering-token <token>

  List all the local peering connections:

    $ miso peering list

  Print the status of a peering connection:

    $ miso peering read -name west-dc

  Delete and close a peering connection:

    $ miso peering delete -name west-dc

  For more examples, ask for subcommand help or view the documentation.
`
