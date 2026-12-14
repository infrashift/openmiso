// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package maint contains the "miso maint" command. It sets or clears the maintenance mode of a node or a service.
package maint

import (
	"flag"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/api"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// cmd is the "miso maint" command. It sets or clears the maintenance mode of
// a node or a service.
type cmd struct {
	UI    cli.Ui
	help  string
	flags *flag.FlagSet
	http  *flags.HTTPFlags

	// flags
	enable    bool
	disable   bool
	reason    string
	serviceID string
}

// New returns the "miso maint" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.enable, "enable", false,
		"Enable maintenance mode.")
	c.flags.BoolVar(&c.disable, "disable", false,
		"Disable maintenance mode.")
	c.flags.StringVar(&c.reason, "reason", "",
		"Text describing the maintenance reason.")
	c.flags.StringVar(&c.serviceID, "service", "",
		"Control maintenance mode for a specific service ID.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run lists, sets or clears the maintenance mode. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// Make sure that the flags do not conflict.
	if c.enable && c.disable {
		c.UI.Error("Only one of -enable or -disable may be provided")
		return 1
	}
	if !c.enable && c.reason != "" {
		c.UI.Error("Reason may only be provided with -enable")
		return 1
	}
	if !c.enable && !c.disable && c.serviceID != "" {
		c.UI.Error("Service requires either -enable or -disable")
		return 1
	}

	// Make the HTTP client.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	a := client.Agent()

	switch {
	case c.enable && c.serviceID == "":
		return c.result(a.EnableNodeMaintenance(c.reason), "enabling node maintenance", "Node maintenance is now enabled")
	case c.enable:
		return c.result(a.EnableServiceMaintenance(c.serviceID, c.reason), "enabling service maintenance",
			fmt.Sprintf("Service maintenance is now enabled for %q", c.serviceID))
	case c.disable && c.serviceID == "":
		return c.result(a.DisableNodeMaintenance(), "disabling node maintenance", "Node maintenance is now disabled")
	case c.disable:
		return c.result(a.DisableServiceMaintenance(c.serviceID), "disabling service maintenance",
			fmt.Sprintf("Service maintenance is now disabled for %q", c.serviceID))
	default:
		return c.list(a)
	}
}

// result shows the error of the action, or the message msg if no error
// occurred. It returns the exit code.
func (c *cmd) result(err error, action, msg string) int {
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error %s: %s", action, err))
		return 1
	}
	c.UI.Output(msg)
	return 0
}

// list writes the node and the services that are in maintenance mode. It
// returns the exit code.
func (c *cmd) list(a *api.Agent) int {
	nodeName, err := a.NodeName()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	checks, err := a.Checks()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error getting checks: %s", err))
		return 1
	}

	for _, check := range checks {
		switch {
		case check.CheckID == "_node_maintenance":
			c.UI.Output("Node:")
			c.UI.Output("  Name:   " + nodeName)
			c.UI.Output("  Reason: " + check.Notes)
			c.UI.Output("")
		case strings.HasPrefix(check.CheckID, "_service_maintenance:"):
			c.UI.Output("Service:")
			c.UI.Output("  ID:     " + check.ServiceID)
			c.UI.Output("  Reason: " + check.Notes)
			c.UI.Output("")
		}
	}

	return 0
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Controls node or service maintenance mode"
	help     = `
Usage: miso maint [options]

  Places a node or service into maintenance mode. During maintenance mode,
  the node or service will be excluded from all queries through the DNS
  or API interfaces, effectively taking it out of the pool of available
  nodes. This is done by registering an additional critical health check.

  When enabling maintenance mode for a node or service, you may optionally
  specify a reason string. This string will appear in the "Notes" field
  of the critical health check which is registered against the node or
  service. If no reason is provided, a default value will be used.

  Maintenance mode is persistent, and will be restored in the event of an
  agent restart. It is therefore required to disable maintenance mode on
  a given node or service before it will be placed back into the pool.

  By default, we operate on the node as a whole. By specifying the
  "-service" argument, this behavior can be changed to enable or disable
  only a specific service.

  If no arguments are given, the agent's maintenance status will be shown.
  This will return blank if nothing is currently under maintenance.
`
)
