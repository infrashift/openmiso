// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package role

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/acl"
)

// The names of the output formats.
const (
	PrettyFormat string = "pretty"
	JSONFormat   string = "json"
)

// Formatter is the output formatter of the role commands.
type Formatter interface {
	FormatRole(role *api.ACLRole) (string, error)
	FormatRoleList(roles []*api.ACLRole) (string, error)
}

// GetSupportedFormats returns the names of the output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// NewFormatter returns the Formatter for the format name. It returns an error
// for an unknown format name.
func NewFormatter(format string, showMeta bool) (formatter Formatter, err error) {
	switch format {
	case PrettyFormat:
		formatter = newPrettyFormatter(showMeta)
	case JSONFormat:
		formatter = newJSONFormatter(showMeta)
	default:
		err = fmt.Errorf("Unknown format: %s", format) //nolint:staticcheck // ST1005: the CLI shows this text to the user, and the text stays the same.
	}

	return formatter, err
}

func newPrettyFormatter(showMeta bool) Formatter {
	return &prettyFormatter{showMeta}
}

type prettyFormatter struct {
	showMeta bool
}

func (f *prettyFormatter) FormatRole(role *api.ACLRole) (string, error) {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "ID:           %s\n", role.ID)
	fmt.Fprintf(&buffer, "Name:         %s\n", role.Name)
	f.writeRoleBody(&buffer, role, "")

	return buffer.String(), nil
}

func (f *prettyFormatter) FormatRoleList(roles []*api.ACLRole) (string, error) {
	var buffer bytes.Buffer

	for _, role := range roles {
		buffer.WriteString(f.formatRoleListEntry(role))
	}

	return buffer.String(), nil
}

func (f *prettyFormatter) formatRoleListEntry(role *api.ACLRole) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "%s:\n", role.Name)
	fmt.Fprintf(&buffer, "   ID:           %s\n", role.ID)
	f.writeRoleBody(&buffer, role, "   ")

	return buffer.String()
}

// writeRoleBody writes the role fields that come after the ID and the name.
// The indent goes before each line.
func (f *prettyFormatter) writeRoleBody(buffer *bytes.Buffer, role *api.ACLRole, indent string) {
	if role.Partition != "" {
		fmt.Fprintf(buffer, "%sPartition:    %s\n", indent, role.Partition)
	}
	if role.Namespace != "" {
		fmt.Fprintf(buffer, "%sNamespace:    %s\n", indent, role.Namespace)
	}
	fmt.Fprintf(buffer, "%sDescription:  %s\n", indent, role.Description)
	if f.showMeta {
		fmt.Fprintf(buffer, "%sHash:         %x\n", indent, role.Hash)
		fmt.Fprintf(buffer, "%sCreate Index: %d\n", indent, role.CreateIndex)
		fmt.Fprintf(buffer, "%sModify Index: %d\n", indent, role.ModifyIndex)
	}
	writePolicies(buffer, role.Policies, indent)
	writeServiceIdentities(buffer, role.ServiceIdentities, indent)
	writeNodeIdentities(buffer, role.NodeIdentities, indent)
	writeTemplatedPolicies(buffer, role.TemplatedPolicies, indent)
}

func writePolicies(buffer *bytes.Buffer, policies []*api.ACLRolePolicyLink, indent string) {
	if len(policies) == 0 {
		return
	}
	fmt.Fprintf(buffer, "%sPolicies:\n", indent)
	for _, policy := range policies {
		fmt.Fprintf(buffer, "%s   %s - %s\n", indent, policy.ID, policy.Name)
	}
}

func writeServiceIdentities(buffer *bytes.Buffer, idents []*api.ACLServiceIdentity, indent string) {
	if len(idents) == 0 {
		return
	}
	fmt.Fprintf(buffer, "%sService Identities:\n", indent)
	for _, svcid := range idents {
		if len(svcid.Datacenters) > 0 {
			fmt.Fprintf(buffer, "%s   %s (Datacenters: %s)\n", indent, svcid.ServiceName, strings.Join(svcid.Datacenters, ", "))
		} else {
			fmt.Fprintf(buffer, "%s   %s (Datacenters: all)\n", indent, svcid.ServiceName)
		}
	}
}

func writeNodeIdentities(buffer *bytes.Buffer, idents []*api.ACLNodeIdentity, indent string) {
	if len(idents) == 0 {
		return
	}
	fmt.Fprintf(buffer, "%sNode Identities:\n", indent)
	for _, nodeid := range idents {
		fmt.Fprintf(buffer, "%s   %s (Datacenter: %s)\n", indent, nodeid.NodeName, nodeid.Datacenter)
	}
}

func writeTemplatedPolicies(buffer *bytes.Buffer, policies []*api.ACLTemplatedPolicy, indent string) {
	if len(policies) == 0 {
		return
	}
	fmt.Fprintf(buffer, "%sTemplated Policies:\n", indent)
	for _, templated := range policies {
		fmt.Fprintf(buffer, "%s   %s\n", indent, acl.TemplatedPolicyText(templated))
	}
}

func newJSONFormatter(showMeta bool) Formatter {
	return &jsonFormatter{showMeta}
}

type jsonFormatter struct {
	showMeta bool
}

func (f *jsonFormatter) FormatRole(role *api.ACLRole) (string, error) {
	b, err := json.MarshalIndent(role, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal role: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user, and the text stays the same.
	}
	return string(b), nil
}

func (f *jsonFormatter) FormatRoleList(roles []*api.ACLRole) (string, error) {
	b, err := json.MarshalIndent(roles, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal roles: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user, and the text stays the same.
	}
	return string(b), nil
}
