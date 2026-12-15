// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package read holds the "miso partition read" command (ADR-0025).
package read

import (
	"context"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/partition"
)

// New returns the "miso partition read" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	name   string
	format string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "", "(Required) The name of the partition.")
	c.flags.StringVar(&c.format, "format", partition.FormatPretty, partition.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the partition.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if c.name == "" {
		c.UI.Error("Missing the required -name flag")
		return 1
	}
	if !partition.FormatIsValid(c.format) {
		c.UI.Error(fmt.Sprintf("Invalid format %q", c.format))
		return 1
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	p, _, err := client.Partitions().Read(context.Background(), c.name, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading the partition %q: %v", c.name, err))
		return 1
	}
	if p == nil {
		c.UI.Error(fmt.Sprintf("Partition %q does not exist", c.name))
		return 1
	}
	text, err := partition.FormatPartition(p, c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error formatting the partition: %v", err))
		return 1
	}
	c.UI.Output(text)
	return 0
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Show a partition"
	help     = `
Usage: miso partition read [options] -name <name>

  Show a partition.

  Example:

    $ miso partition read -name tenant-a
`
)
