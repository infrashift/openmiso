// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package peering

import (
	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

const (
	PeeringFormatJSON   = "json"
	PeeringFormatPretty = "pretty"
)

func GetSupportedFormats() []string {
	return []string{PeeringFormatJSON, PeeringFormatPretty}
}

func FormatIsValid(f string) bool {
	return f == PeeringFormatPretty || f == PeeringFormatJSON
}

func New() *cmd {
	return &cmd{}
}

type cmd struct{}

func (c *cmd) Run(args []string) int {
	return cli.RunResultHelp
}

func (c *cmd) Synopsis() string {
	return synopsis
}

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
