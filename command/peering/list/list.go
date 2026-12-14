// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package list holds the "miso peering list" command.
package list

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/ryanuber/columnize"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/peering"
)

// New returns the "miso peering list" command.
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
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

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

// Run lists the peerings and shows them in the format of the -format flag.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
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

	res, _, err := peerings.List(context.Background(), &api.QueryOptions{})
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error listing peerings: %s", err))
		return 1
	}

	list := peeringList(res)
	sort.Sort(list)

	if c.format == peering.PeeringFormatJSON {
		output, err := json.Marshal(list)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error marshalling JSON: %s", err))
			return 1
		}
		c.UI.Output(string(output))
		return 0
	}

	if len(res) == 0 {
		c.UI.Info("There are no peering connections.")
		return 0
	}

	c.UI.Output(formatTable(list))
	return 0
}

// formatTable returns the text of the pretty format of list. It has one
// header line and one line for each peering.
func formatTable(list peeringList) string {
	result := make([]string, 0, len(list)+1)
	// TODO(peering): Think about more StreamStatus fields here.
	header := "Name\x1fState\x1fImported Svcs\x1fExported Svcs\x1fMeta"
	result = append(result, header)
	for _, peer := range list {
		metaPairs := make([]string, 0, len(peer.Meta))
		for _, k := range slices.Sorted(maps.Keys(peer.Meta)) {
			metaPairs = append(metaPairs, fmt.Sprintf("%s=%s", k, peer.Meta[k]))
		}
		meta := strings.Join(metaPairs, ",")
		line := fmt.Sprintf("%s\x1f%s\x1f%d\x1f%d\x1f%s",
			peer.Name, peer.State, len(peer.StreamStatus.ImportedServices), len(peer.StreamStatus.ExportedServices), meta)
		result = append(result, line)
	}

	return columnize.Format(result, &columnize.Config{Delim: string([]byte{0x1f})})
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
	synopsis = "List peering connections"
	help     = `
Usage: miso peering list [options]

  List all peering connections.  The results will be filtered according
  to ACL policy configuration.

  Example:

    $ miso peering list
`
)

// peeringList is a list of peering connections. Its sort.Interface sorts
// the peerings by name.
type peeringList []*api.Peering

// Len returns the number of peerings.
func (d peeringList) Len() int { return len(d) }

// Less reports whether peering i sorts before peering j.
func (d peeringList) Less(i, j int) bool { return d[i].Name < d[j].Name }

// Swap swaps peerings i and j.
func (d peeringList) Swap(i, j int) { d[i], d[j] = d[j], d[i] }
