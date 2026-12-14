// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package policyread contains the "miso acl policy read" command.
package policyread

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

// New returns the "miso acl policy read" command.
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

	policyID   string
	policyName string
	showMeta   bool
	format     string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.showMeta, "meta", false, "Indicates that policy metadata such "+
		"as the content hash and raft indices should be shown for each entry")
	c.flags.StringVar(&c.policyID, "id", "", "The ID of the policy to read. "+
		"It may be specified as a unique ID prefix but will error if the prefix "+
		"matches multiple policy IDs")
	c.flags.StringVar(&c.policyName, "name", "", "The name of the policy to read.")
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

// Run reads the policy and writes it. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if c.policyID == "" && c.policyName == "" {
		c.UI.Error("Must specify either the -id or -name parameters")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	pol, err := c.readPolicy(client)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	if pol == nil {
		c.UI.Error(fmt.Sprintf("Error policy not found: %s", c.policyName))
		return 1
	}

	return policy.PrintPolicy(c.UI, c.format, c.showMeta, pol)
}

// readPolicy reads the policy that the -id flag or the -name flag gives. It
// returns nil and no error if no policy has the name.
func (c *cmd) readPolicy(client *api.Client) (*api.ACLPolicy, error) {
	if c.policyName != "" && c.policyID == "" {
		pol, err := acl.GetPolicyByName(client, c.policyName)
		if err != nil {
			return nil, fmt.Errorf("Error reading policy %q: %w", "name:"+c.policyName, err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
		}
		return pol, nil
	}

	policyID, err := acl.GetPolicyIDFromPartial(client, c.policyID)
	if err != nil {
		return nil, fmt.Errorf("Error determining policy ID: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	pol, _, err := client.ACL().PolicyRead(policyID, nil)
	if err != nil {
		return nil, fmt.Errorf("Error reading policy %q: %w", "id:"+policyID, err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return pol, nil
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Read an ACL policy"
	help     = `
Usage: miso acl policy read [options] POLICY

    This command will retrieve and print out the details
    of a single policy.

    Read:

        $ miso acl policy read -id fdabbcb5-9de5-4b1a-961f-77214ae88cba

    Read by name:

        $ miso acl policy read -name my-policy

`
)
