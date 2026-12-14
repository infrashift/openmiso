// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package roleread holds the `miso acl role read` command.
package roleread

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl"
	"github.com/infrashift/openmiso/command/acl/role"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the command. The command writes its output to ui.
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

	roleID   string
	roleName string
	showMeta bool
	format   string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.showMeta, "meta", false, "Indicates that role metadata such "+
		"as the content hash and raft indices should be shown for each entry")
	c.flags.StringVar(&c.roleID, "id", "", "The ID of the role to read. "+
		"It may be specified as a unique ID prefix but will error if the prefix "+
		"matches multiple role IDs")
	c.flags.StringVar(&c.roleName, "name", "", "The name of the role to read.")
	c.flags.StringVar(
		&c.format,
		"format",
		role.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(role.GetSupportedFormats(), "|")),
	)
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

	if c.roleID == "" && c.roleName == "" {
		c.UI.Error("Must specify either the -id or -name parameters")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	var r *api.ACLRole
	var ok bool
	if c.roleID != "" {
		r, ok = c.readByID(client)
	} else {
		r, ok = c.readByName(client)
	}
	if !ok {
		return 1
	}

	formatter, err := role.NewFormatter(c.format, c.showMeta)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	out, err := formatter.FormatRole(r)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	if out != "" {
		c.UI.Info(out)
	}

	return 0
}

// readByID reads the role with the ID or the unique ID prefix of the -id
// flag. If it cannot read the role, it shows an error and returns false.
func (c *cmd) readByID(client *api.Client) (*api.ACLRole, bool) {
	roleID, err := acl.GetRoleIDFromPartial(client, c.roleID)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error determining role ID: %v", err))
		return nil, false
	}
	r, _, err := client.ACL().RoleRead(roleID, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading role %q: %v", roleID, err))
		return nil, false
	}
	if r == nil {
		c.UI.Error(fmt.Sprintf("Role not found with ID %q", roleID))
		return nil, false
	}
	return r, true
}

// readByName reads the role with the name of the -name flag. If it cannot
// read the role, it shows an error and returns false.
func (c *cmd) readByName(client *api.Client) (*api.ACLRole, bool) {
	r, _, err := client.ACL().RoleReadByName(c.roleName, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error reading role %q: %v", c.roleName, err))
		return nil, false
	}
	if r == nil {
		c.UI.Error(fmt.Sprintf("Role not found with name %q", c.roleName))
		return nil, false
	}
	return r, true
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Read an ACL role"
	help     = `
Usage: miso acl role read [options] ROLE

    This command will retrieve and print out the details
    of a single role.

    Read:

        $ miso acl role read -id fdabbcb5-9de5-4b1a-961f-77214ae88cba

    Read by name:

        $ miso acl role read -name my-policy

`
)
