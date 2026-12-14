// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package event contains the "miso event" command. It fires a user event in the cluster.
package event

import (
	"flag"
	"fmt"
	"regexp"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso event" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI      cli.Ui
	flags   *flag.FlagSet
	http    *flags.HTTPFlags
	name    string
	node    string
	service string
	tag     string
	help    string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "",
		"Name of the event.")
	c.flags.StringVar(&c.node, "node", "",
		"Regular expression to filter on node names.")
	c.flags.StringVar(&c.service, "service", "",
		"Regular expression to filter on service instances.")
	c.flags.StringVar(&c.tag, "tag", "",
		"Regular expression to filter on service tags. Must be used with -service.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run fires the event. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// The command needs a name.
	if c.name == "" {
		c.UI.Error("Event name must be specified")
		c.UI.Error("")
		c.UI.Error(c.Help())
		return 1
	}

	if !c.validFilters() {
		return 1
	}

	payload, ok := c.payload()
	if !ok {
		return 1
	}

	// Make the HTTP client and test it.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	_, err = client.Agent().NodeName()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	// Make the request.
	event := client.Event()
	params := &api.UserEvent{
		Name:          c.name,
		Payload:       payload,
		NodeFilter:    c.node,
		ServiceFilter: c.service,
		TagFilter:     c.tag,
	}

	// Fire the event.
	id, _, err := event.Fire(params, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error firing event: %s", err))
		return 1
	}

	// Write the ID.
	c.UI.Output(fmt.Sprintf("Event ID: %s", id))
	return 0
}

// payload returns the payload argument of the event, or nil. If the command
// has too many arguments, it shows an error and returns false.
func (c *cmd) payload() ([]byte, bool) {
	args := c.flags.Args()
	switch len(args) {
	case 0:
		return nil, true
	case 1:
		return []byte(args[0]), true
	default:
		c.UI.Error("Too many command line arguments.")
		c.UI.Error("")
		c.UI.Error(c.Help())
		return nil, false
	}
}

// validFilters examines the node, service and tag filters. If a filter is not
// correct, it shows an error and returns false.
func (c *cmd) validFilters() bool {
	filters := []struct{ kind, expr string }{
		{"node", c.node},
		{"service", c.service},
		{"tag", c.tag},
	}
	for _, filter := range filters {
		if filter.expr == "" {
			continue
		}
		if _, err := regexp.Compile(filter.expr); err != nil {
			c.UI.Error(fmt.Sprintf("Failed to compile %s filter regexp: %v", filter.kind, err))
			return false
		}
	}
	if c.tag != "" && c.service == "" {
		c.UI.Error("Cannot provide tag filter without service filter.")
		return false
	}
	return true
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Fire a new event"
	help     = `
Usage: miso event [options] [payload]

  Dispatches a custom user event across a datacenter. An event must provide
  a name, but a payload is optional. Events support filtering using
  regular expressions on node name, service, and tag definitions.
`
)
