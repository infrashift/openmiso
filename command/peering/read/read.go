// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package read holds the "miso peering read" command.
package read

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/peering"
)

// New returns the "miso peering read" command.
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

	c.flags.StringVar(&c.name, "name", "", "(Required) The local name assigned to the peer cluster.")

	c.flags.StringVar(
		&c.format,
		"format",
		peering.PeeringFormatPretty,
		fmt.Sprintf("Output format {%s} (default: %s)", strings.Join(peering.GetSupportedFormats(), "|"), peering.PeeringFormatPretty),
	)

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.PartitionFlag())
	c.help = flags.Usage(help, c.flags)
}

// Run reads the peering with the -name flag and shows it.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.name == "" {
		c.UI.Error("Missing the required -name flag")
		return 1
	}

	if !peering.FormatIsValid(c.format) {
		c.UI.Error(fmt.Sprintf("Invalid format, valid formats are {%s}", strings.Join(peering.GetSupportedFormats(), "|")))
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	peerings := client.Peerings()

	res, _, err := peerings.Read(context.Background(), c.name, &api.QueryOptions{})
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading peering: %s", err))
		return 1
	}

	if res == nil {
		c.UI.Error(fmt.Sprintf("No peering with name %s found.", c.name))
		return 1
	}

	if c.format == peering.PeeringFormatJSON {
		output, err := json.Marshal(res)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error marshalling JSON: %s", err))
			return 1
		}
		c.UI.Output(string(output))
		return 0
	}

	c.UI.Output(formatPeering(res))

	return 0
}

// formatPeering returns the text of the pretty format of p.
func formatPeering(p *api.Peering) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "Name:         %s\n", p.Name)
	fmt.Fprintf(&buffer, "ID:           %s\n", p.ID)
	if p.Partition != "" {
		fmt.Fprintf(&buffer, "Partition:    %s\n", p.Partition)
	}
	if p.DeletedAt != nil {
		fmt.Fprintf(&buffer, "DeletedAt:    %s\n", p.DeletedAt.Format(time.RFC3339))
	}
	fmt.Fprintf(&buffer, "State:        %s\n", p.State)
	if len(p.Meta) > 0 {
		buffer.WriteString("Meta:\n")
		for _, k := range slices.Sorted(maps.Keys(p.Meta)) {
			fmt.Fprintf(&buffer, "    %s=%s\n", k, p.Meta[k])
		}
	}

	buffer.WriteString("\n")
	fmt.Fprintf(&buffer, "Peer ID:               %s\n", p.PeerID)
	fmt.Fprintf(&buffer, "Peer Server Name:      %s\n", p.PeerServerName)
	fmt.Fprintf(&buffer, "Peer CA Pems:          %d\n", len(p.PeerCAPems))
	if len(p.PeerServerAddresses) > 0 {
		buffer.WriteString("Peer Server Addresses:\n")
		for _, v := range p.PeerServerAddresses {
			fmt.Fprintf(&buffer, "    %s\n", v)
		}
	}

	buffer.WriteString("\n")
	fmt.Fprintf(&buffer, "Imported Services: %d\n", len(p.StreamStatus.ImportedServices))
	fmt.Fprintf(&buffer, "Exported Services: %d\n", len(p.StreamStatus.ExportedServices))
	buffer.WriteString("\n")
	fmt.Fprintf(&buffer, "Last Heartbeat:    %v\n", p.StreamStatus.LastHeartbeat)
	fmt.Fprintf(&buffer, "Last Send:         %v\n", p.StreamStatus.LastSend)
	fmt.Fprintf(&buffer, "Last Receive:      %v\n", p.StreamStatus.LastReceive)
	buffer.WriteString("\n")
	fmt.Fprintf(&buffer, "Create Index: %d\n", p.CreateIndex)
	fmt.Fprintf(&buffer, "Modify Index: %d\n", p.ModifyIndex)

	return buffer.String()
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
	synopsis = "Read a peering connection"
	help     = `
Usage: miso peering read [options] -name <peer name>

  Read a peering connection with the provided name.  If one is not found,
  the command will exit with a non-zero code. The result will be filtered according
  to ACL policy configuration.

  Example:

    $ miso peering read -name west-dc
`
)
