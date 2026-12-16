// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package token

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	aclcmd "github.com/infrashift/openmiso/command/acl"
)

const (
	// PrettyFormat is the name of the output format for persons.
	PrettyFormat string = "pretty"
	// JSONFormat is the name of the JSON output format.
	JSONFormat string = "json"

	// indent1 is one level of indent in the expanded pretty output.
	indent1 string = "\t"
	// indent2 is two levels of indent in the expanded pretty output.
	indent2 string = "\t\t"
)

// Formatter defines the methods that write the output of the token commands.
type Formatter interface {
	FormatToken(token *api.ACLToken) (string, error)
	FormatTokenExpanded(token *api.ACLTokenExpanded) (string, error)
	FormatTokenList(tokens []*api.ACLTokenListEntry) (string, error)
}

// GetSupportedFormats returns the names of the output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// NewFormatter returns the Formatter for the output format format. If
// showMeta is true, the pretty format also shows the hash and the indexes.
func NewFormatter(format string, showMeta bool) (Formatter, error) {
	switch format {
	case PrettyFormat:
		return newPrettyFormatter(showMeta), nil
	case JSONFormat:
		return newJSONFormatter(showMeta), nil
	default:
		return nil, fmt.Errorf("Unknown format: %s", format) //nolint:staticcheck // ST1005: the CLI shows this text to the user. Keep it.
	}
}

func newPrettyFormatter(showMeta bool) Formatter {
	return &prettyFormatter{showMeta}
}

type prettyFormatter struct {
	showMeta bool
}

// FormatToken returns the pretty output of token.
func (f *prettyFormatter) FormatToken(token *api.ACLToken) (string, error) {
	var b strings.Builder
	f.writeTokenHeader(&b, token)
	writeTokenLinks(&b, token)
	return b.String(), nil
}

// FormatTokenList returns the pretty output of tokens. An empty line
// separates the tokens.
func (f *prettyFormatter) FormatTokenList(tokens []*api.ACLTokenListEntry) (string, error) {
	var b strings.Builder
	for i, token := range tokens {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(f.formatTokenListEntry(token))
	}
	return b.String(), nil
}

// formatTokenListEntry returns the pretty output of one token of a list.
// The output is the same as the output of FormatToken.
func (f *prettyFormatter) formatTokenListEntry(entry *api.ACLTokenListEntry) string {
	token := &api.ACLToken{
		CreateIndex:         entry.CreateIndex,
		ModifyIndex:         entry.ModifyIndex,
		AccessorID:          entry.AccessorID,
		SecretID:            entry.SecretID,
		Description:         entry.Description,
		Policies:            entry.Policies,
		Roles:               entry.Roles,
		ServiceIdentities:   entry.ServiceIdentities,
		NodeIdentities:      entry.NodeIdentities,
		TemplatedPolicies:   entry.TemplatedPolicies,
		Local:               entry.Local,
		AuthMethod:          entry.AuthMethod,
		ExpirationTime:      entry.ExpirationTime,
		CreateTime:          entry.CreateTime,
		Hash:                entry.Hash,
		Namespace:           entry.Namespace,
		Partition:           entry.Partition,
		AuthMethodNamespace: entry.AuthMethodNamespace,
	}
	var b strings.Builder
	f.writeTokenHeader(&b, token)
	writeTokenLinks(&b, token)
	return b.String()
}

// writeTokenHeader writes the fields that all the pretty outputs of a token
// show first.
func (f *prettyFormatter) writeTokenHeader(b *strings.Builder, token *api.ACLToken) {
	fmt.Fprintf(b, "AccessorID:       %s\n", token.AccessorID)
	fmt.Fprintf(b, "SecretID:         %s\n", token.SecretID)
	if token.Partition != "" {
		fmt.Fprintf(b, "Partition:        %s\n", token.Partition)
	}
	if token.Namespace != "" {
		fmt.Fprintf(b, "Namespace:        %s\n", token.Namespace)
	}
	fmt.Fprintf(b, "Description:      %s\n", token.Description)
	fmt.Fprintf(b, "Local:            %t\n", token.Local)
	if token.AuthMethod != "" {
		fmt.Fprintf(b, "Auth Method:      %s (Namespace: %s)\n", token.AuthMethod, token.AuthMethodNamespace)
	}
	fmt.Fprintf(b, "Create Time:      %v\n", token.CreateTime)
	if token.ExpirationTime != nil && !token.ExpirationTime.IsZero() {
		fmt.Fprintf(b, "Expiration Time:  %v\n", *token.ExpirationTime)
	}
	if f.showMeta {
		fmt.Fprintf(b, "Hash:             %x\n", token.Hash)
		fmt.Fprintf(b, "Create Index:     %d\n", token.CreateIndex)
		fmt.Fprintf(b, "Modify Index:     %d\n", token.ModifyIndex)
	}
}

// writeTokenLinks writes the short list of the policies, the roles and the
// identities of token.
func writeTokenLinks(b *strings.Builder, token *api.ACLToken) {
	if len(token.Policies) > 0 {
		b.WriteString("Policies:\n")
		for _, policy := range token.Policies {
			fmt.Fprintf(b, "   %s - %s\n", policy.ID, policy.Name)
		}
	}
	if len(token.Roles) > 0 {
		b.WriteString("Roles:\n")
		for _, role := range token.Roles {
			fmt.Fprintf(b, "   %s - %s\n", role.ID, role.Name)
		}
	}
	if len(token.ServiceIdentities) > 0 {
		b.WriteString("Service Identities:\n")
		for _, svcid := range token.ServiceIdentities {
			fmt.Fprintf(b, "   %s (Datacenters: %s)\n", svcid.ServiceName, datacenterList(svcid.Datacenters))
		}
	}
	if len(token.NodeIdentities) > 0 {
		b.WriteString("Node Identities:\n")
		for _, nodeid := range token.NodeIdentities {
			fmt.Fprintf(b, "   %s (Datacenter: %s)\n", nodeid.NodeName, nodeid.Datacenter)
		}
	}
	if len(token.TemplatedPolicies) > 0 {
		b.WriteString("Templated Policies:\n")
		for _, templated := range token.TemplatedPolicies {
			fmt.Fprintf(b, "   %s\n", aclcmd.TemplatedPolicyText(templated))
		}
	}
}

// datacenterList returns the datacenters of a service identity as text.
// No datacenters means all the datacenters.
func datacenterList(datacenters []string) string {
	if len(datacenters) == 0 {
		return "all"
	}
	return strings.Join(datacenters, ", ")
}

// FormatTokenExpanded returns the pretty output of token, with the full
// contents of its policies, roles and identities. The output shows the
// layers of the authorizer in sequence.
func (f *prettyFormatter) FormatTokenExpanded(token *api.ACLTokenExpanded) (string, error) {
	w := newExpandedWriter(token)
	f.writeTokenHeader(&w.b, &token.ACLToken)
	w.writeTokenLayer()
	w.writeNamespaceLayer()
	w.writeAgentLayer()
	return w.b.String(), nil
}

// expandedWriter writes the expanded pretty output of one token.
type expandedWriter struct {
	b        strings.Builder
	token    *api.ACLTokenExpanded
	policies map[string]*api.ACLPolicy
	roles    map[string]*api.ACLRole
	entMeta  acl.EnterpriseMeta
}

func newExpandedWriter(token *api.ACLTokenExpanded) *expandedWriter {
	w := &expandedWriter{
		token:    token,
		policies: make(map[string]*api.ACLPolicy, len(token.ExpandedPolicies)),
		roles:    make(map[string]*api.ACLRole, len(token.ExpandedRoles)),
		entMeta:  acl.NewEnterpriseMetaWithPartition(token.Partition, token.Namespace),
	}
	for i := range token.ExpandedPolicies {
		w.policies[token.ExpandedPolicies[i].ID] = &token.ExpandedPolicies[i]
	}
	for i := range token.ExpandedRoles {
		w.roles[token.ExpandedRoles[i].ID] = &token.ExpandedRoles[i]
	}
	return w
}

// policy returns the expanded policy with the ID id. For an unknown ID, it
// returns an empty policy.
func (w *expandedWriter) policy(id string) *api.ACLPolicy {
	if policy, ok := w.policies[id]; ok {
		return policy
	}
	return &api.ACLPolicy{}
}

// role returns the expanded role with the ID id. For an unknown ID, it
// returns an empty role.
func (w *expandedWriter) role(id string) *api.ACLRole {
	if role, ok := w.roles[id]; ok {
		return role
	}
	return &api.ACLRole{}
}

// writeTokenLayer writes layer 0 of the authorizer: the policies, the
// identities and the roles of the token.
func (w *expandedWriter) writeTokenLayer() {
	token := &w.token.ACLToken
	if len(token.Policies) > 0 {
		w.b.WriteString("Policies:\n")
		for _, policyLink := range token.Policies {
			w.writePolicy(w.policy(policyLink.ID), indent1)
		}
	}
	if len(token.ServiceIdentities) > 0 {
		w.b.WriteString("Service Identities:\n")
		for _, svcIdentity := range token.ServiceIdentities {
			w.writeServiceIdentity(svcIdentity, indent1)
		}
	}
	if len(token.NodeIdentities) > 0 {
		w.b.WriteString("Node Identities:\n")
		for _, nodeIdentity := range token.NodeIdentities {
			w.writeNodeIdentity(nodeIdentity, indent1)
		}
	}
	w.writeTemplatedPolicies(token.TemplatedPolicies, "", indent1)
	if len(token.Roles) > 0 {
		w.b.WriteString("Roles:\n")
		for _, roleLink := range token.Roles {
			w.writeRole(w.role(roleLink.ID), indent1)
		}
	}
	w.b.WriteString("=== End of Authorizer Layer 0: Token ===\n")
}

// writeNamespaceLayer writes layer 1 of the authorizer: the default policies
// and roles of the namespace of the token. It writes nothing if the
// namespace has no defaults.
func (w *expandedWriter) writeNamespaceLayer() {
	token := w.token
	if len(token.NamespaceDefaultPolicyIDs) == 0 && len(token.NamespaceDefaultRoleIDs) == 0 {
		return
	}
	w.b.WriteString("=== Start of Authorizer Layer 1: Token Namespace’s Defaults (Inherited) ===\n")
	fmt.Fprintf(&w.b, "Description: ACL Roles inherited by all Tokens in Namespace %q\n\n", token.Namespace)

	w.b.WriteString("Namespace Policy Defaults:\n")
	for _, policyID := range token.NamespaceDefaultPolicyIDs {
		w.writePolicy(w.policy(policyID), indent1)
	}

	w.b.WriteString("Namespace Role Defaults:\n")
	for _, roleID := range token.NamespaceDefaultRoleIDs {
		w.writeRole(w.role(roleID), indent1)
	}

	w.b.WriteString("=== End of Authorizer Layer 1: Token Namespace’s Defaults (Inherited) ===\n")
}

// writeAgentLayer writes layer 2 of the authorizer: the ACL defaults of the
// agent that resolved the token.
func (w *expandedWriter) writeAgentLayer() {
	token := w.token
	w.b.WriteString("=== Start of Authorizer Layer 2: Agent Configuration Defaults (Inherited) ===\n")
	w.b.WriteString("Description: Defined at request-time by the agent that resolves the ACL token; other agents may have different configuration defaults\n")
	fmt.Fprintf(&w.b, "Resolved By Agent: %q\n\n", token.ResolvedByAgent)
	fmt.Fprintf(&w.b, "Default Policy: %s\n", token.AgentACLDefaultPolicy)
	w.b.WriteString(indent1 + "Description: Backstop rule used if no preceding layer has a matching rule (refer to default_policy option in agent configuration)\n\n")
	fmt.Fprintf(&w.b, "Down Policy: %s\n", token.AgentACLDownPolicy)
	w.b.WriteString(indent1 + "Description: Defines what to do if this Token's information cannot be read from the primary_datacenter (refer to down_policy option in agent configuration)\n\n")
}

// writePolicy writes the name, the ID, the description and the rules of
// policy. indent is the indent of the first line.
func (w *expandedWriter) writePolicy(policy *api.ACLPolicy, indent string) {
	fmt.Fprintf(&w.b, "%sPolicy Name: %s\n", indent, policy.Name)
	fmt.Fprintf(&w.b, "%sID: %s\n", indent+indent1, policy.ID)
	fmt.Fprintf(&w.b, "%sDescription: %s\n", indent+indent1, policy.Description)
	w.b.WriteString(indent + indent1 + "Rules:\n")
	w.b.WriteString(indent + indent2)
	w.b.WriteString(strings.ReplaceAll(policy.Rules, "\n", "\n"+indent+indent2))
	w.b.WriteString("\n\n")
}

// writeServiceIdentity writes a service identity and its synthetic policy.
func (w *expandedWriter) writeServiceIdentity(svcIdentity *api.ACLServiceIdentity, indent string) {
	fmt.Fprintf(&w.b, "%sName: %s (Datacenters: %s)\n", indent, svcIdentity.ServiceName, datacenterList(svcIdentity.Datacenters))
	identity := structs.ACLServiceIdentity{ServiceName: svcIdentity.ServiceName, Datacenters: svcIdentity.Datacenters}
	w.writeSyntheticPolicy(identity.SyntheticPolicy(&w.entMeta), indent)
}

// writeNodeIdentity writes a node identity and its synthetic policy.
func (w *expandedWriter) writeNodeIdentity(nodeIdentity *api.ACLNodeIdentity, indent string) {
	fmt.Fprintf(&w.b, "%sName: %s (Datacenter: %s)\n", indent, nodeIdentity.NodeName, nodeIdentity.Datacenter)
	identity := structs.ACLNodeIdentity{NodeName: nodeIdentity.NodeName, Datacenter: nodeIdentity.Datacenter}
	w.writeSyntheticPolicy(identity.SyntheticPolicy(&w.entMeta), indent)
}

// writeTemplatedPolicies writes the templated policies and their synthetic
// policies. It does not write rules for a template that this program does not know.
func (w *expandedWriter) writeTemplatedPolicies(list []*api.ACLTemplatedPolicy, titleIndent, indent string) {
	if len(list) == 0 {
		return
	}
	w.b.WriteString(titleIndent + "Templated Policies:\n")
	for _, t := range list {
		fmt.Fprintf(&w.b, "%sName: %s\n", indent, aclcmd.TemplatedPolicyText(t))
		templated := structs.ACLTemplatedPolicy{TemplateName: t.TemplateName}
		if t.TemplateVariables != nil {
			templated.TemplateVariables = &structs.ACLTemplatedPolicyVariables{Name: t.TemplateVariables.Name}
		}
		policy, err := templated.SyntheticPolicy(&w.entMeta)
		if err != nil {
			fmt.Fprintf(&w.b, "%sError: %v\n\n", indent+indent1, err)
			continue
		}
		w.writeSyntheticPolicy(policy, indent)
	}
}

// writeSyntheticPolicy writes the description and the rules of the policy
// of an identity.
func (w *expandedWriter) writeSyntheticPolicy(policy *structs.ACLPolicy, indent string) {
	fmt.Fprintf(&w.b, "%sDescription: %s\n", indent+indent1, policy.Description)
	w.b.WriteString(indent + indent1 + "Rules:")
	w.b.WriteString(strings.ReplaceAll(policy.Rules, "\n", "\n"+indent+indent2))
	w.b.WriteString("\n\n")
}

// writeRole writes role with its policies and identities.
func (w *expandedWriter) writeRole(role *api.ACLRole, indent string) {
	fmt.Fprintf(&w.b, "%sRole Name: %s\n", indent, role.Name)
	fmt.Fprintf(&w.b, "%sID: %s\n", indent+indent1, role.ID)
	fmt.Fprintf(&w.b, "%sDescription: %s\n", indent+indent1, role.Description)

	if len(role.Policies) > 0 {
		w.b.WriteString(indent + indent1 + "Policies:\n")
		for _, policyLink := range role.Policies {
			w.writePolicy(w.policy(policyLink.ID), indent+indent2)
		}
	}
	if len(role.ServiceIdentities) > 0 {
		w.b.WriteString(indent + indent1 + "Service Identities:\n")
		for _, svcIdentity := range role.ServiceIdentities {
			w.writeServiceIdentity(svcIdentity, indent+indent2)
		}
	}
	if len(role.NodeIdentities) > 0 {
		w.b.WriteString(indent + indent1 + "Node Identities:\n")
		for _, nodeIdentity := range role.NodeIdentities {
			w.writeNodeIdentity(nodeIdentity, indent+indent2)
		}
	}
	w.writeTemplatedPolicies(role.TemplatedPolicies, indent+indent1, indent+indent2)
}

func newJSONFormatter(showMeta bool) Formatter {
	return &jsonFormatter{showMeta}
}

// jsonFormatter writes the JSON output. The JSON output always has all the
// fields, so it does not use showMeta.
type jsonFormatter struct {
	showMeta bool
}

// FormatTokenList returns the JSON output of tokens.
func (f *jsonFormatter) FormatTokenList(tokens []*api.ACLTokenListEntry) (string, error) {
	b, err := json.MarshalIndent(tokens, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal tokens: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user. Keep it.
	}
	return string(b), nil
}

// FormatToken returns the JSON output of token.
func (f *jsonFormatter) FormatToken(token *api.ACLToken) (string, error) {
	b, err := json.MarshalIndent(token, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal token: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user. Keep it.
	}
	return string(b), nil
}

// FormatTokenExpanded returns the JSON output of token.
func (f *jsonFormatter) FormatTokenExpanded(token *api.ACLTokenExpanded) (string, error) {
	b, err := json.MarshalIndent(token, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal token: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user. Keep it.
	}
	return string(b), nil
}
