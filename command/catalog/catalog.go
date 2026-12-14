// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package catalog holds the parent command of the catalog commands and
// the helpers that the list commands share.
package catalog

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the parent command of the catalog commands.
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
	synopsis = "Interact with the catalog"
	help     = `
Usage: miso catalog <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso's catalog. The
  catalog should not be confused with the agent, although the APIs and
  responses may be similar.

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  List all datacenters:

      $ miso catalog datacenters

  List all nodes:

      $ miso catalog nodes

  List all services:

      $ miso catalog services

  For more examples, ask for subcommand help or view the documentation.
`
)
