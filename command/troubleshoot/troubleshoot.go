// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package troubleshoot contains the "miso troubleshoot" command. Its subcommands find faults in the service mesh.
package troubleshoot

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso troubleshoot" command.
func New() *cmd {
	return &cmd{}
}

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

const synopsis = `CLI tools for troubleshooting OpenMiso service mesh`

const help = `
Usage: miso troubleshoot <subcommand> [options]

  This command has subcommands for troubleshooting the service mesh.

  Here are some simple examples, and more detailed examples are available
  in the subcommands or the documentation.

  Troubleshoot Get Upstreams

    $ miso troubleshoot upstreams

  Troubleshoot Proxy

    $ miso troubleshoot proxy -upstream [options]

  For more examples, ask for subcommand help or view the documentation.
`
