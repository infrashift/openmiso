// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package list holds the "miso namespace list" command (ADR-0024).
package list

import (
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/namespace"
)

// New returns the "miso namespace list" command.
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
	c.flags.StringVar(&c.format, "format", namespace.FormatPretty, namespace.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the namespaces that the token can read.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if !namespace.FormatIsValid(c.format) {
		c.UI.Error(fmt.Sprintf("Invalid format %q", c.format))
		return 1
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	list, _, err := client.Namespaces().List(nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error listing the namespaces: %v", err))
		return 1
	}
	text, err := namespace.FormatNamespaceList(list, c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error formatting the namespaces: %v", err))
		return 1
	}
	c.UI.Output(text)
	return 0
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
	synopsis = "List the namespaces"
	help     = `
Usage: miso namespace list [options]

  List the namespaces that the token can read.

  Example:

    $ miso namespace list -format json
`
)
