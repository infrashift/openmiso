// SPDX-License-Identifier: MPL-2.0

// Package templatedpolicypreview contains the "miso acl templated-policy preview" command.
package templatedpolicypreview

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl"
	"github.com/infrashift/openmiso/command/acl/policy"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl templated-policy preview" command.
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
	vars   []string
	format string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "", "The name of the templated policy.")
	c.flags.Var((*flags.AppendSliceValue)(&c.vars), "var", "Variable of the templated "+
		"policy. May be specified multiple times. Format is VARIABLE:VALUE, for example name:api")
	c.flags.StringVar(
		&c.format,
		"format",
		policy.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(policy.GetSupportedFormats(), "|")),
	)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run shows the policy of the template. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.name == "" {
		c.UI.Error("Must specify the -name parameter")
		return 1
	}
	vars, err := acl.ExtractTemplateVariables(c.vars)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	templated := &api.ACLTemplatedPolicy{TemplateName: c.name, TemplateVariables: vars}
	p, _, err := client.ACL().TemplatedPolicyPreview(templated, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to preview the templated policy: %v", err))
		return 1
	}

	return policy.PrintPolicy(c.UI, c.format, false, p)
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Show the policy that an ACL templated policy makes"
	help     = `
Usage: miso acl templated-policy preview [options]

    This command shows the policy that a templated policy makes with the
    given variables. It does not write the policy.

    Example:

        $ miso acl templated-policy preview -name builtin/service -var name:api
`
)
