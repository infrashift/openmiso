// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package tokenupdate holds the "miso acl token update" command.
package tokenupdate

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl"
	"github.com/infrashift/openmiso/command/acl/token"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso acl token update" command. It writes to ui.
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

	tokenAccessorID     string
	policyIDs           []string
	appendPolicyIDs     []string
	policyNames         []string
	appendPolicyNames   []string
	roleIDs             []string
	appendRoleIDs       []string
	roleNames           []string
	appendRoleNames     []string
	serviceIdents       []string
	nodeIdents          []string
	templated           acl.TemplatedPolicyFlags
	appendNodeIdents    []string
	appendServiceIdents []string
	description         string
	showMeta            bool
	format              string

	// DEPRECATED
	mergeServiceIdents bool
	mergeNodeIdents    bool
	mergeRoles         bool
	mergePolicies      bool
	tokenID            string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.showMeta, "meta", false, "Indicates that token metadata such "+
		"as the content hash and raft indices should be shown for each entry")
	c.flags.StringVar(&c.tokenAccessorID, "accessor-id", "", "The Accessor ID of the token to update. "+
		"It may be specified as a unique ID prefix but will error if the prefix "+
		"matches multiple token Accessor IDs")
	c.flags.StringVar(&c.description, "description", "", "A description of the token")
	c.flags.Var((*flags.AppendSliceValue)(&c.policyIDs), "policy-id", "ID of a "+
		"policy to use for this token. Overwrites existing policies. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendPolicyIDs), "append-policy-id", "ID of a "+
		"policy to use for this token. The token retains existing policies. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.policyNames), "policy-name", "Name of a "+
		"policy to use for this token. Overwrites existing policies. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendPolicyNames), "append-policy-name", "Name of a "+
		"policy to add to this token. The token retains existing policies. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.roleIDs), "role-id", "ID of a "+
		"role to use for this token. Overwrites existing roles. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.roleNames), "role-name", "Name of a "+
		"role to use for this token. Overwrites existing roles. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendRoleIDs), "append-role-id", "ID of a "+
		"role to add to this token. The token retains existing roles. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendRoleNames), "append-role-name", "Name of a "+
		"role to add to this token. The token retains existing roles. May be specified multiple times")
	c.flags.Var((*flags.AppendSliceValue)(&c.serviceIdents), "service-identity", "Name of a "+
		"service identity to use for this token. May be specified multiple times. Format is "+
		"the SERVICENAME or SERVICENAME:DATACENTER1,DATACENTER2,...")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendServiceIdents), "append-service-identity", "Name of a "+
		"service identity to use for this token. This token retains existing service identities. May be specified "+
		"multiple times. Format is the SERVICENAME or SERVICENAME:DATACENTER1,DATACENTER2,...")
	c.flags.Var((*flags.AppendSliceValue)(&c.nodeIdents), "node-identity", "Name of a "+
		"node identity to use for this token. May be specified multiple times. Format is "+
		"NODENAME:DATACENTER")
	c.flags.Var((*flags.AppendSliceValue)(&c.appendNodeIdents), "append-node-identity", "Name of a "+
		"node identity to use for this token. This token retains existing node identities. May be "+
		"specified multiple times. Format is NODENAME:DATACENTER")
	c.templated.AddFlags(c.flags, "token")
	c.templated.AddAppendFlag(c.flags, "token")
	c.flags.StringVar(
		&c.format,
		"format",
		token.PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(token.GetSupportedFormats(), "|")),
	)

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)

	c.initDeprecated()
}

// initDeprecated adds the deprecated flags. The help does not show them.
func (c *cmd) initDeprecated() {
	c.flags.StringVar(&c.tokenID, "id", "", "DEPRECATED. Use -accessor-id instead.")
	c.flags.BoolVar(&c.mergePolicies, "merge-policies", false, "DEPRECATED. "+
		"Use -append-policy-id or -append-policy-name instead.")
	c.flags.BoolVar(&c.mergeRoles, "merge-roles", false, "DEPRECATED. "+
		"Use -append-role-id or -append-role-name instead.")
	c.flags.BoolVar(&c.mergeServiceIdents, "merge-service-identities", false, "DEPRECATED. "+
		"Use -append-service-identity instead.")
	c.flags.BoolVar(&c.mergeNodeIdents, "merge-node-identities", false, "DEPRECATED. "+
		"Use -append-node-identity instead.")
}

// Run reads the token, applies the changes of the flags and writes the token.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	tokenAccessor, ok := c.accessorID()
	if !ok {
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	tok, err := acl.GetTokenAccessorIDFromPartial(client, tokenAccessor)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error determining token ID: %v", err))
		return 1
	}

	t, _, err := client.ACL().TokenRead(tok, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error when retrieving current token: %v", err))
		return 1
	}

	if !c.applyChanges(client, t) {
		return 1
	}

	t, _, err = client.ACL().TokenUpdate(t, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to update token %s: %v", tok, err))
		return 1
	}

	return c.show(t)
}

// accessorID returns the accessor ID of the flags. It accepts the deprecated
// -id flag with a warning. If there is no ID, it shows an error and returns
// false.
func (c *cmd) accessorID() (string, bool) {
	if c.tokenAccessorID != "" {
		return c.tokenAccessorID, true
	}
	if c.tokenID == "" {
		c.UI.Error("Cannot update a token without specifying the -accessor-id parameter")
		return "", false
	}
	c.UI.Warn("Use the -accessor-id parameter to specify token by Accessor ID")
	return c.tokenID, true
}

// applyChanges applies the changes of the flags to t. If an error occurs, it
// shows the error and returns false.
func (c *cmd) applyChanges(client *api.Client, t *api.ACLToken) bool {
	if c.description != "" {
		// Change the description only if the user gives a new one. So the
		// CLI cannot clear a description. But an update that does not give
		// a description does not delete the current description. If this is
		// a problem, add an explicit `-remove-description` flag.
		t.Description = c.description
	}

	parsedServiceIdents, ok := c.parseServiceIdents()
	if !ok {
		return false
	}
	parsedNodeIdents, ok := c.parseNodeIdents()
	if !ok {
		return false
	}
	templatedPolicies, err := c.templated.Apply(t.TemplatedPolicies)
	if err != nil {
		c.UI.Error(err.Error())
		return false
	}

	if !c.applyPolicies(client, t) || !c.applyRoles(client, t) {
		return false
	}

	c.applyServiceIdents(t, parsedServiceIdents)
	c.applyNodeIdents(t, parsedNodeIdents)
	t.TemplatedPolicies = templatedPolicies
	return true
}

// parseServiceIdents parses the -service-identity or the
// -append-service-identity flags. The user cannot give the two flags together.
// If an error occurs, it shows the error and returns false.
func (c *cmd) parseServiceIdents() ([]*api.ACLServiceIdentity, bool) {
	raw := c.serviceIdents
	if len(c.appendServiceIdents) > 0 {
		if len(c.serviceIdents) > 0 {
			c.UI.Error("Cannot combine the use of service-identity flag with append-service-identity. " +
				"To set or overwrite existing service identities, use -service-identity. " +
				"To append to existing service identities, use -append-service-identity.")
			return nil, false
		}
		raw = c.appendServiceIdents
	}

	parsed, err := acl.ExtractServiceIdentities(raw)
	if err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}
	return parsed, true
}

// parseNodeIdents parses the -node-identity or the -append-node-identity
// flags. The user cannot give the two flags together. If an error occurs, it
// shows the error and returns false.
func (c *cmd) parseNodeIdents() ([]*api.ACLNodeIdentity, bool) {
	raw := c.nodeIdents
	if len(c.appendNodeIdents) > 0 {
		if len(c.nodeIdents) > 0 {
			c.UI.Error("Cannot combine the use of node-identity flag with append-node-identity. " +
				"To set or overwrite existing node identities, use -node-identity. " +
				"To append to existing node identities, use -append-node-identity.")
			return nil, false
		}
		raw = c.appendNodeIdents
	}

	parsed, err := acl.ExtractNodeIdentities(raw)
	if err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}
	return parsed, true
}

// applyPolicies applies the policy flags to t. If an error occurs, it shows
// the error and returns false.
func (c *cmd) applyPolicies(client *api.Client, t *api.ACLToken) bool {
	if c.mergePolicies {
		c.UI.Warn("merge-policies is deprecated and will be removed in a future OpenMiso version. " +
			"Use `append-policy-name` or `append-policy-id` instead.")
		return c.addPolicies(client, t, c.policyNames, c.policyIDs, true)
	}

	hasAddPolicyFields := len(c.appendPolicyNames) > 0 || len(c.appendPolicyIDs) > 0
	hasPolicyFields := len(c.policyIDs) > 0 || len(c.policyNames) > 0
	if hasPolicyFields && hasAddPolicyFields {
		c.UI.Error("Cannot combine the use of policy-id/policy-name flags with append- variants. " +
			"To set or overwrite existing policies, use -policy-id or -policy-name. " +
			"To append to existing policies, use -append-policy-id or -append-policy-name.")
		return false
	}

	if hasPolicyFields {
		t.Policies = nil
		return c.addPolicies(client, t, c.policyNames, c.policyIDs, false)
	}
	return c.addPolicies(client, t, c.appendPolicyNames, c.appendPolicyIDs, false)
}

// addPolicies adds the policies with the names names and the partial IDs
// partialIDs to t. The agent resolves the names. If skipKnown is true, it
// does not add a policy that t already has. If an error occurs, it shows
// the error and returns false.
func (c *cmd) addPolicies(client *api.Client, t *api.ACLToken, names, partialIDs []string, skipKnown bool) bool {
	for _, policyName := range names {
		if !skipKnown || !hasLink(t.Policies, policyName, "") {
			t.Policies = append(t.Policies, &api.ACLTokenPolicyLink{Name: policyName})
		}
	}

	for _, partialID := range partialIDs {
		policyID, err := acl.GetPolicyIDFromPartial(client, partialID)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error resolving policy ID %s: %v", partialID, err))
			return false
		}
		if !skipKnown || !hasLink(t.Policies, "", policyID) {
			t.Policies = append(t.Policies, &api.ACLTokenPolicyLink{ID: policyID})
		}
	}
	return true
}

// applyRoles applies the role flags to t. If an error occurs, it shows the
// error and returns false.
func (c *cmd) applyRoles(client *api.Client, t *api.ACLToken) bool {
	if c.mergeRoles {
		c.UI.Warn("merge-roles is deprecated and will be removed in a future OpenMiso version. " +
			"Use `append-role-name` or `append-role-id` instead.")
		return c.addRoles(client, t, c.roleNames, c.roleIDs, true)
	}

	hasAddRoleFields := len(c.appendRoleNames) > 0 || len(c.appendRoleIDs) > 0
	hasRoleFields := len(c.roleIDs) > 0 || len(c.roleNames) > 0
	if hasRoleFields && hasAddRoleFields {
		c.UI.Error("Cannot combine the use of role-id/role-name flags with append- variants. " +
			"To set or overwrite existing roles, use -role-id or -role-name. " +
			"To append to existing roles, use -append-role-id or -append-role-name.")
		return false
	}

	if hasRoleFields {
		t.Roles = nil
		return c.addRoles(client, t, c.roleNames, c.roleIDs, false)
	}
	return c.addRoles(client, t, c.appendRoleNames, c.appendRoleIDs, false)
}

// addRoles adds the roles with the names names and the partial IDs
// partialIDs to t. The agent resolves the names. If skipKnown is true, it
// does not add a role that t already has. If an error occurs, it shows the
// error and returns false.
func (c *cmd) addRoles(client *api.Client, t *api.ACLToken, names, partialIDs []string, skipKnown bool) bool {
	for _, roleName := range names {
		if !skipKnown || !hasLink(t.Roles, roleName, "") {
			t.Roles = append(t.Roles, &api.ACLTokenRoleLink{Name: roleName})
		}
	}

	for _, partialID := range partialIDs {
		roleID, err := acl.GetRoleIDFromPartial(client, partialID)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error resolving role ID %s: %v", partialID, err))
			return false
		}
		if !skipKnown || !hasLink(t.Roles, "", roleID) {
			t.Roles = append(t.Roles, &api.ACLTokenRoleLink{ID: roleID})
		}
	}
	return true
}

// hasLink returns true if links has a link with the name name or with the
// ID id. An empty name or ID does not match.
func hasLink(links []*api.ACLLink, name, id string) bool {
	for _, link := range links {
		if (name != "" && link.Name == name) || (id != "" && link.ID == id) {
			return true
		}
	}
	return false
}

// applyServiceIdents applies the parsed service identities to t. In the
// append or the merge mode, an identity replaces the identity of t with the
// same service name. Else the identities replace all the identities of t.
// If the user gives no service identities, t keeps its identities.
func (c *cmd) applyServiceIdents(t *api.ACLToken, parsed []*api.ACLServiceIdentity) {
	if !c.mergeServiceIdents && len(c.appendServiceIdents) == 0 {
		if len(c.serviceIdents) > 0 {
			t.ServiceIdentities = parsed
		}
		return
	}

	for _, svcid := range parsed {
		found := -1
		for i, link := range t.ServiceIdentities {
			if link.ServiceName == svcid.ServiceName {
				found = i
				break
			}
		}

		if found == -1 {
			t.ServiceIdentities = append(t.ServiceIdentities, svcid)
		} else {
			t.ServiceIdentities[found] = svcid
		}
	}
}

// applyNodeIdents applies the parsed node identities to t. In the append or
// the merge mode, it adds each identity that t does not have. Else the
// identities replace all the identities of t. If the user gives no node
// identities, t keeps its identities.
func (c *cmd) applyNodeIdents(t *api.ACLToken, parsed []*api.ACLNodeIdentity) {
	if !c.mergeNodeIdents && len(c.appendNodeIdents) == 0 {
		if len(c.nodeIdents) > 0 {
			t.NodeIdentities = parsed
		}
		return
	}

	for _, nodeid := range parsed {
		found := false
		for _, link := range t.NodeIdentities {
			if link.NodeName == nodeid.NodeName && link.Datacenter == nodeid.Datacenter {
				found = true
				break
			}
		}

		if !found {
			t.NodeIdentities = append(t.NodeIdentities, nodeid)
		}
	}
}

// show writes t in the output format of the flags and returns the exit code.
func (c *cmd) show(t *api.ACLToken) int {
	formatter, err := token.NewFormatter(c.format, c.showMeta)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	out, err := formatter.FormatToken(t)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	if out != "" {
		c.UI.Info(out)
	}
	return 0
}

// Synopsis returns the short help text.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the full help text.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Update an ACL token"
	help     = `
Usage: miso acl token update [options]

    This command will update a token. Some parts such as marking the token local
    cannot be changed.

    Update the description of a token. The token keeps its policies:

        $ miso acl token update -accessor-id abcd -description "replication"

    Add a policy to the policies of the token:

        $ miso acl token update -accessor-id abcd -append-policy-name "token-replication"

    Update all editable fields of the token:

        $ miso acl token update -accessor-id abcd \
                                  -description "replication" \
                                  -policy-name "token-replication" \
                                  -role-name "db-updater"
`
)
