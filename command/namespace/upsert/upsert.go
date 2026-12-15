// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package upsert holds the "miso namespace create" and the
// "miso namespace update" commands (ADR-0024).
package upsert

import (
	"flag"
	"fmt"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/namespace"
)

// NewCreate returns the "miso namespace create" command.
func NewCreate(ui cli.Ui) *cmd {
	c := &cmd{UI: ui, create: true}
	c.init()
	return c
}

// NewUpdate returns the "miso namespace update" command.
func NewUpdate(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the create or the update command.
type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	http   *flags.HTTPFlags
	help   string
	create bool

	name           string
	description    flags.StringValue
	meta           flags.FlagMapValue
	policyDefaults flags.AppendSliceValue
	roleDefaults   flags.AppendSliceValue
	format         string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.name, "name", "", "(Required) The name of the namespace.")
	c.flags.Var(&c.description, "description", "The description of the namespace.")
	c.flags.Var(&c.meta, "meta", "A key=value pair of metadata. You can use this flag more than one time.")
	c.flags.Var(&c.policyDefaults, "default-policy-name", "The name of a policy that each token of the namespace gets. "+
		"You can use this flag more than one time. In an update, the flag replaces the list.")
	c.flags.Var(&c.roleDefaults, "default-role-name", "The name of a role that each token of the namespace gets. "+
		"You can use this flag more than one time. In an update, the flag replaces the list.")
	c.flags.StringVar(&c.format, "format", namespace.FormatPretty, namespace.FormatHelp)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	if c.create {
		c.help = flags.Usage(createHelp, c.flags)
	} else {
		c.help = flags.Usage(updateHelp, c.flags)
	}
}

// Run creates or changes the namespace.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if c.name == "" {
		c.UI.Error("Missing the required -name flag")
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

	ns, err := c.definition(client)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	var out *api.Namespace
	if c.create {
		out, _, err = client.Namespaces().Create(ns, nil)
	} else {
		out, _, err = client.Namespaces().Update(ns, nil)
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error writing the namespace %q: %v", c.name, err))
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

// definition gives the definition to write. An update starts from the
// current definition and changes only the fields of the flags.
func (c *cmd) definition(client *api.Client) (*api.Namespace, error) {
	ns := &api.Namespace{Name: c.name}
	if !c.create {
		current, _, err := client.Namespaces().Read(c.name, nil)
		if err != nil {
			return nil, fmt.Errorf("Error reading the namespace %q: %w", c.name, err) //nolint:staticcheck // ST1005: the command shows this text as an error line.
		}
		if current == nil {
			return nil, fmt.Errorf("Namespace %q does not exist", c.name) //nolint:staticcheck // ST1005: the command shows this text as an error line.
		}
		ns = current
	}
	c.description.Merge(&ns.Description)
	if len(c.meta) > 0 {
		if ns.Meta == nil {
			ns.Meta = make(map[string]string, len(c.meta))
		}
		for k, v := range c.meta {
			ns.Meta[k] = v
		}
	}
	if len(c.policyDefaults) == 0 && len(c.roleDefaults) == 0 {
		return ns, nil
	}
	if ns.ACLs == nil {
		ns.ACLs = &api.NamespaceACLConfig{}
	}
	if len(c.policyDefaults) > 0 {
		ns.ACLs.PolicyDefaults = namedLinks(c.policyDefaults)
	}
	if len(c.roleDefaults) > 0 {
		ns.ACLs.RoleDefaults = namedLinks(c.roleDefaults)
	}
	return ns, nil
}

// namedLinks gives one link for each name.
func namedLinks(names []string) []api.ACLLink {
	links := make([]api.ACLLink, 0, len(names))
	for _, n := range names {
		links = append(links, api.ACLLink{Name: n})
	}
	return links
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	if c.create {
		return createSynopsis
	}
	return updateSynopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	createSynopsis = "Create a namespace"
	createHelp     = `
Usage: miso namespace create [options] -name <name>

  Create a namespace. The name has lowercase letters, digits and hyphens.

  Example:

    $ miso namespace create -name team-a -description "Team A" \
        -default-policy-name team-a-read
`
	updateSynopsis = "Change a namespace"
	updateHelp     = `
Usage: miso namespace update [options] -name <name>

  Change a namespace. The command changes only the fields of the flags
  that you give.

  Example:

    $ miso namespace update -name team-a -description "Team A services"
`
)
