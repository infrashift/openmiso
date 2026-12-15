// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package write holds the "miso partition write" command (ADR-0025).
package write

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/helpers"
	"github.com/infrashift/openmiso/command/partition"
	"github.com/infrashift/openmiso/internal/cueconfig"
)

// New returns the "miso partition write" command.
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

	format string

	// testStdin is the input of the tests.
	testStdin io.Reader
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.format, "format", partition.FormatPretty, partition.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run creates or replaces the partition of the file.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if !partition.FormatIsValid(c.format) {
		c.UI.Error(fmt.Sprintf("Invalid format %q", c.format))
		return 1
	}
	rest := c.flags.Args()
	if len(rest) != 1 {
		c.UI.Error("Give exactly one argument: the file of the partition, or - for the standard input")
		return 1
	}
	data, err := helpers.LoadDataSourceNoRaw(rest[0], c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to load data: %v", err))
		return 1
	}
	p, err := parsePartition(data)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to decode the partition: %v", err))
		return 1
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	out, _, err := client.Partitions().Update(context.Background(), p, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing the partition %q: %v", p.Name, err))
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

// parsePartition decodes a partition definition from CUE or JSON data. The
// keys can use snake case or camel case.
func parsePartition(data string) (*api.Partition, error) {
	raw, err := cueconfig.DecodeMap("partition", data)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var p api.Partition
	if err := json.Unmarshal(encoded, &p); err != nil {
		return nil, err
	}
	if p.Name == "" {
		return nil, fmt.Errorf("the definition has no name")
	}
	return &p, nil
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
	synopsis = "Create or replace a partition from a file"
	help     = `
Usage: miso partition write [options] <file>

  Create or replace a partition from a CUE or JSON file. Use - to read the
  standard input. The definition replaces each field of the partition.

  Example file:

    name:           "tenant-a"
    description:    "Tenant A"
    disable_gossip: false

  Example:

    $ miso partition write tenant-a.cue
`
)
