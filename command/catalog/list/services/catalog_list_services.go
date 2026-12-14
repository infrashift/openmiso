// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package services holds the "miso catalog services" command.
package services

import (
	"bytes"
	"flag"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso catalog services" command.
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
	node     string
	nodeMeta map[string]string
	tags     bool
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.node, "node", "",
		"Node `id or name` for which to list services.")
	c.flags.Var((*flags.FlagMapValue)(&c.nodeMeta), "node-meta", "Metadata to "+
		"filter nodes with the given `key=value` pairs. If specified, only "+
		"services running on nodes matching the given metadata will be returned. "+
		"This flag may be specified multiple times to filter on multiple sources "+
		"of metadata.")
	c.flags.BoolVar(&c.tags, "tags", false, "Display each service's tags as a "+
		"comma-separated list beside each service entry.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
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

	services, ok := c.listServices(client)
	if !ok {
		return 1
	}

	// Handle the edge case where there are no services that match the query.
	if len(services) == 0 {
		c.UI.Error("No services match the given query - try expanding your search.")
		return 0
	}

	// Order the map for consistent output
	order := make([]string, 0, len(services))
	for k := range services {
		order = append(order, k)
	}
	sort.Strings(order)

	if !c.tags {
		for _, s := range order {
			c.UI.Output(s)
		}
		return 0
	}

	out, err := tagTable(services, order)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error flushing tabwriter: %s", err))
		return 1
	}
	c.UI.Output(out)
	return 0
}

// listServices gets the service names and their tags. When the request
// fails, it shows the error and returns false.
func (c *cmd) listServices(client *api.Client) (map[string][]string, bool) {
	opts := &api.QueryOptions{
		NodeMeta: c.nodeMeta,
	}
	if c.node == "" {
		services, _, err := client.Catalog().Services(opts)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error listing services: %s", err))
			return nil, false
		}
		return services, true
	}

	catalogNode, _, err := client.Catalog().Node(c.node, opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error listing services for node: %s", err))
		return nil, false
	}
	if catalogNode == nil {
		return nil, true
	}
	services := make(map[string][]string, len(catalogNode.Services))
	for _, s := range catalogNode.Services {
		services[s.Service] = append(services[s.Service], s.Tags...)
	}
	return services, true
}

// tagTable returns a table with one row for each service in order. The row
// holds the service name and its sorted tags, separated by commas.
func tagTable(services map[string][]string, order []string) (string, error) {
	var b bytes.Buffer
	tw := tabwriter.NewWriter(&b, 0, 2, 6, ' ', 0)
	for _, s := range order {
		sort.Strings(services[s])
		if _, err := fmt.Fprintf(tw, "%s\t%s\n", s, strings.Join(services[s], ",")); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return strings.TrimSpace(b.String()), nil
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Lists all registered services in a datacenter"
	help     = `
Usage: miso catalog services [options]

  Retrieves the list of services registered in a given datacenter. By default, the
  datacenter of the local agent is queried.

  To retrieve the list of services:

      $ miso catalog services

  To include the services' tags in the output:

      $ miso catalog services -tags

  To list services which run on a particular node:

      $ miso catalog services -node=web

  To filter services on node metadata:

      $ miso catalog services -node-meta="foo=bar"

  For a full list of options and examples, please see the OpenMiso documentation.
`
)
