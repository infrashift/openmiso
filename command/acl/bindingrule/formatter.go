// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package bindingrule

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/infrashift/openmiso/api"
)

// The names of the output formats.
const (
	PrettyFormat string = "pretty"
	JSONFormat   string = "json"
)

// Formatter is the output formatter of the binding rule commands.
type Formatter interface {
	FormatBindingRule(rule *api.ACLBindingRule) (string, error)
	FormatBindingRuleList(rules []*api.ACLBindingRule) (string, error)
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

func (f *prettyFormatter) FormatBindingRule(rule *api.ACLBindingRule) (string, error) {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "ID:           %s\n", rule.ID)
	f.writeBindingRuleBody(&buffer, rule, "")

	return buffer.String(), nil
}

func (f *prettyFormatter) FormatBindingRuleList(rules []*api.ACLBindingRule) (string, error) {
	var buffer bytes.Buffer

	for _, rule := range rules {
		buffer.WriteString(f.formatBindingRuleListEntry(rule))
	}

	return buffer.String(), nil
}

func (f *prettyFormatter) formatBindingRuleListEntry(rule *api.ACLBindingRule) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "%s:\n", rule.ID)
	f.writeBindingRuleBody(&buffer, rule, "   ")

	return buffer.String()
}

// writeBindingRuleBody writes the binding rule fields that come after the ID.
// The indent goes before each line.
func (f *prettyFormatter) writeBindingRuleBody(buffer *bytes.Buffer, rule *api.ACLBindingRule, indent string) {
	if rule.Partition != "" {
		fmt.Fprintf(buffer, "%sPartition:    %s\n", indent, rule.Partition)
	}
	if rule.Namespace != "" {
		fmt.Fprintf(buffer, "%sNamespace:    %s\n", indent, rule.Namespace)
	}
	fmt.Fprintf(buffer, "%sAuthMethod:   %s\n", indent, rule.AuthMethod)
	fmt.Fprintf(buffer, "%sDescription:  %s\n", indent, rule.Description)
	fmt.Fprintf(buffer, "%sBindType:     %s\n", indent, rule.BindType)
	fmt.Fprintf(buffer, "%sBindName:     %s\n", indent, rule.BindName)
	if rule.BindVars != nil {
		fmt.Fprintf(buffer, "%sBindVars:     Name: %s\n", indent, rule.BindVars.Name)
	}
	fmt.Fprintf(buffer, "%sSelector:     %s\n", indent, rule.Selector)
	if f.showMeta {
		fmt.Fprintf(buffer, "%sCreate Index: %d\n", indent, rule.CreateIndex)
		fmt.Fprintf(buffer, "%sModify Index: %d\n", indent, rule.ModifyIndex)
	}
}

func newJSONFormatter(showMeta bool) Formatter {
	return &jsonFormatter{showMeta}
}

type jsonFormatter struct {
	showMeta bool
}

func (f *jsonFormatter) FormatBindingRule(rule *api.ACLBindingRule) (string, error) {
	b, err := json.MarshalIndent(rule, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal binding rule: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user, and the text stays the same.
	}
	return string(b), nil
}

func (f *jsonFormatter) FormatBindingRuleList(rules []*api.ACLBindingRule) (string, error) {
	b, err := json.MarshalIndent(rules, "", "    ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal binding rules: %w", err) //nolint:staticcheck // ST1005: the CLI shows this text to the user, and the text stays the same.
	}
	return string(b), nil
}
