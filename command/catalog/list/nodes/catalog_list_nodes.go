// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package nodes holds the "miso catalog nodes" command.
package nodes

import (
	"flag"
	"fmt"
	"io"

	"github.com/infrashift/openmiso/command/catalog"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/helpers"
	"github.com/ryanuber/columnize"
)

// New returns the "miso catalog nodes" command.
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

	// flags
	detailed bool
	near     string
	nodeMeta map[string]string
	service  string
	filter   string

	testStdin io.Reader
}

// init sets up command flags and help text
func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.filter, "filter", "", "Filter to use with the request")
	c.flags.BoolVar(&c.detailed, "detailed", false, "Output detailed information about "+
		"the nodes including their addresses and metadata.")
	c.flags.StringVar(&c.near, "near", "", "Node name to sort the node list in ascending "+
		"order based on estimated round-trip time from that node. "+
		"Passing \"_agent\" will use this agent's node for sorting.")
	c.flags.Var((*flags.FlagMapValue)(&c.nodeMeta), "node-meta", "Metadata to "+
		"filter nodes with the given `key=value` pairs. This flag may be "+
		"specified multiple times to filter on multiple sources of metadata.")
	c.flags.StringVar(&c.service, "service", "", "Service `id or name` to filter nodes. "+
		"Only nodes which are providing the given service will be returned.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.PartitionFlag())
	c.help = flags.Usage(help, c.flags)
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if l := len(c.flags.Args()); l > 0 {
		c.UI.Error(fmt.Sprintf("Too many arguments (expected 0, got %d)", l))
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	if c.filter != "" {
		data, err := helpers.LoadDataSource(c.filter, c.testStdin)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Could not process filter argument: %v", err))
			return 1
		}
		c.filter = data
	}

	nodes, ok := c.listNodes(client)
	if !ok {
		return 1
	}

	// Handle the edge case where there are no nodes that match the query.
	if len(nodes) == 0 {
		c.UI.Error("No nodes match the given query - try expanding your search.")
		return 0
	}

	c.UI.Info(printNodes(nodes, c.detailed))

	return 0
}

// listNodes gets the nodes that match the flags. When the request fails, it
// shows the error and returns false.
func (c *cmd) listNodes(client *api.Client) ([]*api.Node, bool) {
	opts := &api.QueryOptions{
		Near:     c.near,
		NodeMeta: c.nodeMeta,
		Filter:   c.filter,
	}
	if c.service != "" {
		services, _, err := client.Catalog().Service(c.service, "", opts)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error listing nodes for service: %s", err))
			return nil, false
		}
		return serviceNodes(services), true
	}

	nodes, _, err := client.Catalog().Nodes(opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error listing nodes: %s", err))
		return nil, false
	}
	return nodes, true
}

// serviceNodes returns one node for each service instance.
func serviceNodes(services []*api.CatalogService) []*api.Node {
	nodes := make([]*api.Node, len(services))
	for i, s := range services {
		nodes[i] = &api.Node{
			ID:              s.ID,
			Node:            s.Node,
			Address:         s.Address,
			Datacenter:      s.Datacenter,
			TaggedAddresses: s.TaggedAddresses,
			Meta:            s.NodeMeta,
			CreateIndex:     s.CreateIndex,
			ModifyIndex:     s.ModifyIndex,
		}
	}
	return nodes
}

// printNodes accepts a list of nodes and returns information about the nodes
// in a table.
func printNodes(nodes []*api.Node, detailed bool) string {
	result := detailedNodes(nodes, detailed)

	return columnize.Format(result, &columnize.Config{Delim: string([]byte{0x1f})})
}

func detailedNodes(nodes []*api.Node, detailed bool) []string {
	result := make([]string, 0, len(nodes)+1)
	header := catalog.NodesHeader(detailed)
	result = append(result, header)

	for _, node := range nodes {
		result = append(result, catalog.NodeRow(node, detailed))
	}

	return result
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Lists all nodes in the given datacenter"
	help     = `
Usage: miso catalog nodes [options]

  Retrieves the list of nodes registered in a given datacenter. By default, the
  datacenter of the local agent is queried.

  To retrieve the list of nodes:

      $ miso catalog nodes

  To print detailed information including full node IDs, tagged addresses, and
  metadata information:

      $ miso catalog nodes -detailed

  To list nodes which are running a particular service:

      $ miso catalog nodes -service=web

  To filter by node metadata:

      $ miso catalog nodes -node-meta="foo=bar"

  To sort nodes by estimated round-trip time from node-web:

      $ miso catalog nodes -near=node-web

  For a full list of options and examples, please see the OpenMiso documentation.
`
)
