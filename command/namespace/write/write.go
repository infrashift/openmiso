// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package write holds the "miso namespace write" command (ADR-0024).
package write

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/helpers"
	"github.com/infrashift/openmiso/command/namespace"
	"github.com/infrashift/openmiso/internal/cueconfig"
)

// New returns the "miso namespace write" command.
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
	c.flags.StringVar(&c.format, "format", namespace.FormatPretty, namespace.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run creates or replaces the namespace of the file.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if !namespace.FormatIsValid(c.format) {
		c.UI.Error(fmt.Sprintf("Invalid format %q", c.format))
		return 1
	}
	rest := c.flags.Args()
	if len(rest) != 1 {
		c.UI.Error("Give exactly one argument: the file of the namespace, or - for the standard input")
		return 1
	}
	data, err := helpers.LoadDataSourceNoRaw(rest[0], c.testStdin)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to load data: %v", err))
		return 1
	}
	ns, err := parseNamespace(data)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to decode the namespace: %v", err))
		return 1
	}
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	out, _, err := client.Namespaces().Update(ns, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing the namespace %q: %v", ns.Name, err))
		return 1
	}
	text, err := namespace.FormatNamespace(out, c.format)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error formatting the namespace: %v", err))
		return 1
	}
	c.UI.Output(text)
	return 0
}

// parseNamespace decodes a namespace definition from CUE or JSON data. The
// keys can use snake case or camel case.
func parseNamespace(data string) (*api.Namespace, error) {
	raw, err := cueconfig.DecodeMap("namespace", data)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var ns api.Namespace
	if err := json.Unmarshal(encoded, &ns); err != nil {
		return nil, err
	}
	if ns.Name == "" {
		return nil, fmt.Errorf("the definition has no name")
	}
	return &ns, nil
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
	synopsis = "Create or replace a namespace from a file"
	help     = `
Usage: miso namespace write [options] <file>

  Create or replace a namespace from a CUE or JSON file. Use - to read the
  standard input. The definition replaces each field of the namespace.

  Example file:

    name:        "team-a"
    description: "Team A"
    acls: policy_defaults: [{name: "team-a-read"}]
    meta: owner: "ops"

  Example:

    $ miso namespace write team-a.cue
`
)
