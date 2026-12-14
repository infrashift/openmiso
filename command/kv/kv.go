// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package kv holds the parent command of the key-value store commands.
package kv

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the parent command of the key-value store commands.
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
	synopsis = "Interact with the key-value store"
	help     = `
Usage: miso kv <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso's key-value
  store. Here are some simple examples, and more detailed examples are
  available in the subcommands or the documentation.

  Create or update the key named "redis/config/connections" with the value "5":

      $ miso kv put redis/config/connections 5

  Read this value back:

      $ miso kv get redis/config/connections

  Or get detailed key information:

      $ miso kv get -detailed redis/config/connections

  Finally, delete the key:

      $ miso kv delete redis/config/connections

  For more examples, ask for subcommand help or view the documentation.
`
)
