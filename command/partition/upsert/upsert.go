// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package upsert holds the "miso partition create" and "miso partition
// update" commands (ADR-0025).
package upsert

import (
	"context"
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/partition"
)

// NewCreate returns the "miso partition create" command.
func NewCreate(ui cli.Ui) *cmd {
	c := &cmd{UI: ui, create: true}
	c.init()
	return c
}

// NewUpdate returns the "miso partition update" command.
func NewUpdate(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the create or the update command.
type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	http   *flags.HTTPFlags
	help   string
	create bool

	name          string
	description   flags.StringValue
	disableGossip flags.BoolValue
	format        string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "", "(Required) The name of the partition.")
	c.flags.Var(&c.description, "description", "The description of the partition.")
	c.flags.Var(&c.disableGossip, "disable-gossip", "Stop the LAN gossip pool of the partition on the servers. "+
		"Then no client agent can join the partition.")
	c.flags.StringVar(&c.format, "format", partition.FormatPretty, partition.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	if c.create {
		c.help = flags.Usage(createHelp, c.flags)
	} else {
		c.help = flags.Usage(updateHelp, c.flags)
	}
}

// Run creates or changes the partition.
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

	ctx := context.Background()
	p, err := c.definition(ctx, client)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	var out *api.Partition
	if c.create {
		out, _, err = client.Partitions().Create(ctx, p, nil)
	} else {
		out, _, err = client.Partitions().Update(ctx, p, nil)
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing the partition %q: %v", c.name, err))
		return 1
	}
	text, err := partition.FormatPartition(out, c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error formatting the partition: %v", err))
		return 1
	}
	c.UI.Output(text)
	return 0
}

// definition gives the definition to write. An update starts from the
// current definition and changes only the fields of the flags.
func (c *cmd) definition(ctx context.Context, client *api.Client) (*api.Partition, error) {
	p := &api.Partition{Name: c.name}
	if !c.create {
		current, _, err := client.Partitions().Read(ctx, c.name, nil)
		if err != nil {
			return nil, fmt.Errorf("Error reading the partition %q: %w", c.name, err) //nolint:staticcheck // ST1005: the command shows this text as an error line.
		}
		if current == nil {
			return nil, fmt.Errorf("Partition %q does not exist", c.name) //nolint:staticcheck // ST1005: the command shows this text as an error line.
		}
		p = current
	}
	c.description.Merge(&p.Description)
	c.disableGossip.Merge(&p.DisableGossip)
	return p, nil
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	if c.create {
		return createSynopsis
	}
	return updateSynopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	createSynopsis = "Create a partition"
	createHelp     = `
Usage: miso partition create [options] -name <name>

  Create a partition. The name has lowercase letters, digits and hyphens.
  Each server of the datacenter must support partitions.

  Example:

    $ miso partition create -name tenant-a -description "Tenant A"
`
	updateSynopsis = "Change a partition"
	updateHelp     = `
Usage: miso partition update [options] -name <name>

  Change a partition. The command changes only the fields of the flags
  that you give.

  Example:

    $ miso partition update -name tenant-a -disable-gossip=true
`
)
