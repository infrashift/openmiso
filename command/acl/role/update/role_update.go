// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package roleupdate holds the `miso acl role update` command.
package roleupdate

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

	roleID        string
	name          string
	description   string
	policyIDs     []string
	policyNames   []string
	serviceIdents []string
	nodeIdents    []string
	templated     acl.TemplatedPolicyFlags

	noMerge  bool
	showMeta bool
	format   string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.showMeta, "meta", false, "Indicates that role metadata such "+
		"as the content hash and raft indices should be shown for each entry")
	c.flags.StringVar(&c.roleID, "id", "", "The ID of the role to update. "+
		"It may be specified as a unique ID prefix but will error if the prefix "+
		"matches multiple role IDs")
	c.flags.StringVar(&c.name, "name", "", "The role name.")
	c.flags.StringVar(&c.description, "description", "", "A description of the role")
	c.flags.Var((*flags.AppendSliceValue)(&c.policyIDs), "policy-id", "ID of a "+
		"policy to use for this role. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.policyNames), "policy-name", "Name of a "+
		"policy to use for this role. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.serviceIdents), "service-identity", "Name of a "+
		"service identity to use for this role. May be specified multiple times. Format is "+
		"the SERVICENAME or SERVICENAME:DATACENTER1,DATACENTER2,...")
	c.flags.Var((*flags.AppendSliceValue)(&c.nodeIdents), "node-identity", "Name of a "+
		"node identity to use for this role. May be specified multiple times. Format is "+
		"NODENAME:DATACENTER")
	c.templated.AddFlags(c.flags, "role")
	c.flags.BoolVar(&c.noMerge, "no-merge", false, "Do not merge the current role "+
		"information with what is provided to the command. Instead overwrite all fields "+
		"with the exception of the role ID which is immutable.")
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

	if c.roleID == "" {
		c.UI.Error("Cannot update a role without specifying the -id parameter")
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	r, ok := c.buildRole(client)
	if !ok {
		return 1
	}

	updated, _, err := client.ACL().RoleUpdate(r, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error updating role %q: %v", r.ID, err))
		return 1
	}

	return c.printRole(updated)
}

// buildRole reads the current role and makes the updated role from it and
// from the flags. If it cannot make the role, it shows an error and returns
// false.
func (c *cmd) buildRole(client *api.Client) (*api.ACLRole, bool) {
	roleID, err := acl.GetRoleIDFromPartial(client, c.roleID)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error determining role ID: %v", err))
		return nil, false
	}

	parsedServiceIdents, err := acl.ExtractServiceIdentities(c.serviceIdents)
	if err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}

	parsedNodeIdents, err := acl.ExtractNodeIdentities(c.nodeIdents)
	if err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}

	// Read the current role in the two modes. Then the command can show a
	// clear error if the role does not exist.
	currentRole, _, err := client.ACL().RoleRead(roleID, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error when retrieving current role: %v", err))
		return nil, false
	}
	if currentRole == nil {
		c.UI.Error(fmt.Sprintf("Role not found with ID %q", roleID))
		return nil, false
	}

	if c.noMerge {
		return c.replaceRole(client, roleID, parsedServiceIdents, parsedNodeIdents)
	}
	return c.mergeRole(client, currentRole, parsedServiceIdents, parsedNodeIdents)
}

// replaceRole makes a new role from the flags only. It keeps only the
// resolved role ID.
func (c *cmd) replaceRole(
	client *api.Client,
	roleID string,
	serviceIdents []*api.ACLServiceIdentity,
	nodeIdents []*api.ACLNodeIdentity,
) (*api.ACLRole, bool) {
	r := &api.ACLRole{
		ID:                roleID,
		Name:              c.name,
		Description:       c.description,
		ServiceIdentities: serviceIdents,
		NodeIdentities:    nodeIdents,
		TemplatedPolicies: c.templated.Policies,
	}

	for _, policyName := range c.policyNames {
		// The agent resolves the policy names to IDs. The command does not
		// resolve them, because the agent does it equally well.
		r.Policies = append(r.Policies, &api.ACLRolePolicyLink{Name: policyName})
	}

	for _, partialID := range c.policyIDs {
		policyID, ok := c.resolvePolicyID(client, partialID)
		if !ok {
			return nil, false
		}
		r.Policies = append(r.Policies, &api.ACLRolePolicyLink{ID: policyID})
	}
	return r, true
}

// mergeRole adds the values of the flags to the current role.
func (c *cmd) mergeRole(
	client *api.Client,
	r *api.ACLRole,
	serviceIdents []*api.ACLServiceIdentity,
	nodeIdents []*api.ACLNodeIdentity,
) (*api.ACLRole, bool) {
	if c.name != "" {
		r.Name = c.name
	}
	if c.description != "" {
		r.Description = c.description
	}

	for _, policyName := range c.policyNames {
		// The agent resolves the policy names to IDs. The command does not
		// resolve them, because the agent does it equally well.
		if !hasPolicyName(r.Policies, policyName) {
			r.Policies = append(r.Policies, &api.ACLRolePolicyLink{Name: policyName})
		}
	}

	for _, partialID := range c.policyIDs {
		policyID, ok := c.resolvePolicyID(client, partialID)
		if !ok {
			return nil, false
		}
		if !hasPolicyID(r.Policies, policyID) {
			r.Policies = append(r.Policies, &api.ACLRolePolicyLink{ID: policyID})
		}
	}

	r.ServiceIdentities = mergeServiceIdentities(r.ServiceIdentities, serviceIdents)
	r.NodeIdentities = mergeNodeIdentities(r.NodeIdentities, nodeIdents)
	// The server removes the duplicates.
	r.TemplatedPolicies = append(r.TemplatedPolicies, c.templated.Policies...)
	return r, true
}

// resolvePolicyID returns the full policy ID for a policy ID or a unique
// prefix of a policy ID. If it cannot find the policy, it shows an error and
// returns false.
func (c *cmd) resolvePolicyID(client *api.Client, partialID string) (string, bool) {
	policyID, err := acl.GetPolicyIDFromPartial(client, partialID)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error resolving policy ID %s: %v", partialID, err))
		return "", false
	}
	return policyID, true
}

func hasPolicyName(links []*api.ACLRolePolicyLink, name string) bool {
	for _, link := range links {
		if link.Name == name {
			return true
		}
	}
	return false
}

func hasPolicyID(links []*api.ACLRolePolicyLink, id string) bool {
	for _, link := range links {
		if link.ID == id {
			return true
		}
	}
	return false
}

// mergeServiceIdentities adds each new service identity to the current list.
// A new identity replaces a current identity with the same service name.
func mergeServiceIdentities(current, added []*api.ACLServiceIdentity) []*api.ACLServiceIdentity {
	for _, svcid := range added {
		found := -1
		for i, link := range current {
			if link.ServiceName == svcid.ServiceName {
				found = i
				break
			}
		}

		if found != -1 {
			current[found] = svcid
		} else {
			current = append(current, svcid)
		}
	}
	return current
}

// mergeNodeIdentities adds each new node identity to the current list. It
// does not add an identity that has the same node name and datacenter as a
// current identity.
func mergeNodeIdentities(current, added []*api.ACLNodeIdentity) []*api.ACLNodeIdentity {
	for _, nodeid := range added {
		found := false
		for _, link := range current {
			if link.NodeName == nodeid.NodeName && link.Datacenter == nodeid.Datacenter {
				found = true
				break
			}
		}

		if !found {
			current = append(current, nodeid)
		}
	}
	return current
}

// printRole shows the role in the output format. It returns the exit code.
func (c *cmd) printRole(r *api.ACLRole) int {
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

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Update an ACL role"
	help     = `
Usage: miso acl role update [options]

  Updates a role. By default it will merge the role information with its
  current state so that you do not have to provide all parameters. This
  behavior can be disabled by passing -no-merge.

  Rename the role:

          $ miso acl role update -id abcd -name "better-name"

  Update all editable fields of the role:

          $ miso acl role update -id abcd \
                                   -name "better-name" \
                                   -description "replication" \
                                   -policy-name "token-replication" \
                                   -service-identity "web"
`
)
