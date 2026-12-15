// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package delete holds the "miso partition delete" command (ADR-0025).
package delete

import (
	"context"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso partition delete" command.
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

	name string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "", "(Required) The name of the partition.")
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run marks the partition for delete.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if c.name == "" {
		c.UI.Error("Missing the required -name flag")
		return 1
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	if _, err := client.Partitions().Delete(context.Background(), c.name, nil); err != nil {
		c.UI.Error(fmt.Sprintf("Error deleting the partition %q: %v", c.name, err))
		return 1
	}
	c.UI.Info(fmt.Sprintf("The partition %q has a delete request. The servers delete its data and then the partition.", c.name))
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
	synopsis = "Delete a partition and its data"
	help     = `
Usage: miso partition delete [options] -name <name>

  Mark a partition for delete. The servers delete the data of the
  partition, and then the partition. The default partition cannot be
  deleted.

  Example:

    $ miso partition delete -name tenant-a
`
)
