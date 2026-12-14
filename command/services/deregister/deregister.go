// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package deregister holds the "miso services deregister" command.
package deregister

import (
	"flag"
	"fmt"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/services"
)

// New returns the "miso services deregister" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	http   *flags.HTTPFlags
	help   string
	flagID string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.flagID, "id", "",
		"ID to delete. This must not be set if arguments are given.")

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

	// Check for arg validation
	args = c.flags.Args()
	if len(args) == 0 && c.flagID == "" {
		c.UI.Error("Service deregistration requires at least one argument or -id.")
		return 1
	} else if len(args) > 0 && c.flagID != "" {
		c.UI.Error("Service deregistration requires arguments or -id, not both.")
		return 1
	}

	svcs := []*api.AgentServiceRegistration{{
		ID: c.flagID,
	}}
	if len(args) > 0 {
		var err error
		svcs, err = services.FromFiles(c.UI, args)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error: %s", err))
			return 1
		}
	}

	return c.deregister(svcs)
}

// deregister removes each service from the local agent. It uses the service
// ID, or the service name when the ID is empty. It returns the exit code.
func (c *cmd) deregister(svcs []*api.AgentServiceRegistration) int {
	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	for _, svc := range svcs {
		id := svc.ID
		if id == "" {
			id = svc.Name
		}
		if id == "" {
			continue
		}

		if err := client.Agent().ServiceDeregister(id); err != nil {
			c.UI.Error(fmt.Sprintf("Error deregistering service %q: %s",
				id, err))
			return 1
		}

		c.UI.Output(fmt.Sprintf("Deregistered service: %s", id))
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
	synopsis = "Deregister services with the local agent"
	help     = `
Usage: miso services deregister [options] [FILE...]

  Deregister one or more services that were previously registered with
  the local agent.

      $ miso services deregister web.cue db.cue

  The -id flag may be used to deregister a single service by ID:

      $ miso services deregister -id=web

  Services are deregistered from the local agent catalog. This command must
  be run against the same agent where the service was registered.
`
)
