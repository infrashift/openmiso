// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
)

// The output formats of the policy commands.
const (
	PrettyFormat string = "pretty"
	JSONFormat   string = "json"
)

// Formatter writes policies in an output format.
type Formatter interface {
	FormatPolicy(policy *api.ACLPolicy) (string, error)
	FormatPolicyList(policies []*api.ACLPolicyListEntry) (string, error)
}

// GetSupportedFormats returns the supported output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// NewFormatter returns the Formatter of the output format format. showMeta
// adds the hash and the Raft indexes to the output.
func NewFormatter(format string, showMeta bool) (Formatter, error) {
	switch format {
	case PrettyFormat:
		return newPrettyFormatter(showMeta), nil
	case JSONFormat:
		return newJSONFormatter(showMeta), nil
	default:
		return nil, fmt.Errorf("unknown format: %s", format)
	}
}

// newPrettyFormatter returns the Formatter of the pretty format.
func newPrettyFormatter(showMeta bool) Formatter {
	return &prettyFormatter{showMeta}
}

// prettyFormatter writes policies as aligned text.
type prettyFormatter struct {
	showMeta bool
}

// FormatPolicy writes one policy with its rules.
func (f *prettyFormatter) FormatPolicy(policy *api.ACLPolicy) (string, error) {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "ID:           %s\n", policy.ID)
	fmt.Fprintf(&buffer, "Name:         %s\n", policy.Name)
	if policy.Partition != "" {
		fmt.Fprintf(&buffer, "Partition:    %s\n", policy.Partition)
	}
	if policy.Namespace != "" {
		fmt.Fprintf(&buffer, "Namespace:    %s\n", policy.Namespace)
	}
	fmt.Fprintf(&buffer, "Description:  %s\n", policy.Description)
	fmt.Fprintf(&buffer, "Datacenters:  %s\n", strings.Join(policy.Datacenters, ", "))
	if f.showMeta {
		fmt.Fprintf(&buffer, "Hash:         %x\n", policy.Hash)
		fmt.Fprintf(&buffer, "Create Index: %d\n", policy.CreateIndex)
		fmt.Fprintf(&buffer, "Modify Index: %d\n", policy.ModifyIndex)
	}
	buffer.WriteString("Rules:\n")
	buffer.WriteString(policy.Rules)

	return buffer.String(), nil
}

// FormatPolicyList writes each policy of the list, without its rules.
func (f *prettyFormatter) FormatPolicyList(policies []*api.ACLPolicyListEntry) (string, error) {
	var buffer bytes.Buffer

	for _, policy := range policies {
		buffer.WriteString(f.formatPolicyListEntry(policy))
	}

	return buffer.String(), nil
}

// formatPolicyListEntry writes one policy of a list.
func (f *prettyFormatter) formatPolicyListEntry(policy *api.ACLPolicyListEntry) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "%s:\n", policy.Name)
	fmt.Fprintf(&buffer, "   ID:           %s\n", policy.ID)
	if policy.Partition != "" {
		fmt.Fprintf(&buffer, "   Partition:    %s\n", policy.Partition)
	}
	if policy.Namespace != "" {
		fmt.Fprintf(&buffer, "   Namespace:    %s\n", policy.Namespace)
	}
	fmt.Fprintf(&buffer, "   Description:  %s\n", policy.Description)
	fmt.Fprintf(&buffer, "   Datacenters:  %s\n", strings.Join(policy.Datacenters, ", "))
	if f.showMeta {
		fmt.Fprintf(&buffer, "   Hash:         %x\n", policy.Hash)
		fmt.Fprintf(&buffer, "   Create Index: %d\n", policy.CreateIndex)
		fmt.Fprintf(&buffer, "   Modify Index: %d\n", policy.ModifyIndex)
	}

	return buffer.String()
}

// newJSONFormatter returns the Formatter of the JSON format.
func newJSONFormatter(showMeta bool) Formatter {
	return &jsonFormatter{showMeta}
}

// jsonFormatter writes policies as indented JSON.
type jsonFormatter struct {
	showMeta bool
}

// FormatPolicy writes one policy as JSON.
func (f *jsonFormatter) FormatPolicy(policy *api.ACLPolicy) (string, error) {
	b, err := json.MarshalIndent(policy, "", "    ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal policy: %w", err)
	}
	return string(b), nil
}

// FormatPolicyList writes a list of policies as JSON.
func (f *jsonFormatter) FormatPolicyList(policies []*api.ACLPolicyListEntry) (string, error) {
	b, err := json.MarshalIndent(policies, "", "    ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal policies: %w", err)
	}
	return string(b), nil
}

// PrintPolicy writes the policy p to ui in the output format format. It
// returns the exit code of the command.
func PrintPolicy(ui cli.Ui, format string, showMeta bool, p *api.ACLPolicy) int {
	formatter, err := NewFormatter(format, showMeta)
	if err != nil {
		ui.Error(err.Error())
		return 1
	}
	out, err := formatter.FormatPolicy(p)
	return printOutput(ui, out, err)
}

// PrintPolicyList writes the policies to ui in the output format format. It
// returns the exit code of the command.
func PrintPolicyList(ui cli.Ui, format string, showMeta bool, policies []*api.ACLPolicyListEntry) int {
	formatter, err := NewFormatter(format, showMeta)
	if err != nil {
		ui.Error(err.Error())
		return 1
	}
	out, err := formatter.FormatPolicyList(policies)
	return printOutput(ui, out, err)
}

// printOutput writes out to ui, or the error err. It returns the exit code.
func printOutput(ui cli.Ui, out string, err error) int {
	if err != nil {
		ui.Error(err.Error())
		return 1
	}
	if out != "" {
		ui.Info(out)
	}
	return 0
}
