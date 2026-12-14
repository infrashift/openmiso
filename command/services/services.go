// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package services holds the parent command of the service commands and
// the loader of service definition files.
package services

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the parent command of the service commands.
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
	synopsis = "Interact with services"
	help     = `
Usage: miso services <subcommand> [options] [args]

  This command has subcommands for interacting with services. The subcommands
  default to working with services registered with the local agent. Please see
  the "miso catalog" command for interacting with the entire catalog.

  For more examples, ask for subcommand help or view the documentation.
`
)
