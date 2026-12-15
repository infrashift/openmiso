// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package partition holds the "miso partition" command and the output
// formats of its subcommands (ADR-0025).
package partition

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// The output formats of the partition subcommands.
const (
	// FormatJSON is the JSON output format.
	FormatJSON = "json"
	// FormatPretty is the text output format for persons.
	FormatPretty = "pretty"
)

// FormatIsValid returns true when f is the name of an output format.
func FormatIsValid(f string) bool {
	return f == FormatPretty || f == FormatJSON
}

// FormatHelp is the help text of the -format flag.
const FormatHelp = "The output format. It is \"pretty\" or \"json\"."

// FormatPartition gives the text of p in the output format.
func FormatPartition(p *api.Partition, format string) (string, error) {
	if format == FormatJSON {
		out, err := json.MarshalIndent(p, "", "  ")
		return string(out), err
	}
	rows := []string{
		"Name:\t" + p.Name,
		"Description:\t" + p.Description,
		fmt.Sprintf("Disable gossip:\t%t", p.DisableGossip),
	}
	if p.DeletedAt != nil {
		rows = append(rows, "Deleted at:\t"+p.DeletedAt.Format(time.RFC3339))
	}
	rows = append(rows,
		fmt.Sprintf("Create index:\t%d", p.CreateIndex),
		fmt.Sprintf("Modify index:\t%d", p.ModifyIndex))

	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	if _, err := io.WriteString(w, strings.Join(rows, "\n")+"\n"); err != nil {
		return "", err
	}
	if err := w.Flush(); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// FormatPartitionList gives the text of the partitions in the output
// format.
func FormatPartitionList(list []*api.Partition, format string) (string, error) {
	if format == FormatJSON {
		out, err := json.MarshalIndent(list, "", "  ")
		return string(out), err
	}
	parts := make([]string, 0, len(list))
	for _, p := range list {
		text, err := FormatPartition(p, format)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n"), nil
}

// New returns the "miso partition" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso partition" command.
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

const synopsis = "Create and manage the admin partitions"

const help = `
Usage: miso partition <subcommand> [options] [args]

  This command has subcommands to manage the admin partitions. A partition
  isolates the nodes, the namespaces, the KV entries and the ACL data of a
  tenant. Only the primary datacenter has partitions.

  Create a partition:

    $ miso partition create -name tenant-a -description "Tenant A"

  Change the description of a partition:

    $ miso partition update -name tenant-a -description "Tenant A services"

  Create or replace a partition from a CUE or JSON file:

    $ miso partition write tenant-a.cue

  Show a partition:

    $ miso partition read -name tenant-a

  List the partitions:

    $ miso partition list

  Delete a partition and its data:

    $ miso partition delete -name tenant-a

  For more examples, ask for the help of a subcommand.
`
