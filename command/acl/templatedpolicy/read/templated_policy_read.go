// SPDX-License-Identifier: MPL-2.0

// Package templatedpolicyread contains the "miso acl templated-policy read" command.
package templatedpolicyread

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/acl/templatedpolicy"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl templated-policy read" command.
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
	c.flags.StringVar(&c.name, "name", "", "The name of the templated policy to read.")
	c.flags.StringVar(
		&c.format,
		"format",
		templatedpolicy.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(templatedpolicy.GetSupportedFormats(), "|")),
	)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run reads the template and writes it. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.name == "" {
		c.UI.Error("Must specify the -name parameter")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	template, _, err := client.ACL().TemplatedPolicyReadByName(c.name, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading templated policy %q: %v", c.name, err))
		return 1
	}
	if template == nil {
		c.UI.Error(fmt.Sprintf("Templated policy not found: %s", c.name))
		return 1
	}

	return templatedpolicy.PrintTemplate(c.UI, c.format, template)
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Read an ACL templated policy"
	help     = `
Usage: miso acl templated-policy read [options]

    This command shows the variables and the rules of a templated policy.

    Example:

        $ miso acl templated-policy read -name builtin/service
`
)
