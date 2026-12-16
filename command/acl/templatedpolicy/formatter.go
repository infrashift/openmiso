// SPDX-License-Identifier: MPL-2.0

package templatedpolicy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
)

// The output formats of the templated policy commands.
const (
	PrettyFormat string = "pretty"
	JSONFormat   string = "json"
)

// GetSupportedFormats returns the supported output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// PrintTemplate writes one template to ui in the output format. It returns the
// exit code of the command.
func PrintTemplate(ui cli.Ui, format string, t *api.ACLTemplatedPolicyResponse) int {
	return printOutput(ui, format, t, func() string { return prettyTemplate(t) })
}

// PrintTemplateList writes the templates to ui in the output format. It returns
// the exit code of the command.
func PrintTemplateList(ui cli.Ui, format string, templates map[string]api.ACLTemplatedPolicyResponse) int {
	return printOutput(ui, format, templates, func() string {
		return strings.Join(slices.Sorted(maps.Keys(templates)), "\n")
	})
}

// prettyTemplate returns the text for one template.
func prettyTemplate(t *api.ACLTemplatedPolicyResponse) string {
	var b strings.Builder
	variables, example := "None", ""
	if t.Schema != "" {
		variables, example = "\n    Name: String - Required", " -var name:api"
	}
	fmt.Fprintf(&b, "Name:            %s\n", t.TemplateName)
	fmt.Fprintf(&b, "Input variables: %s\n", variables)
	fmt.Fprintf(&b, "Example usage:\n    miso acl token create -templated-policy %s%s\n", t.TemplateName, example)
	fmt.Fprintf(&b, "Rules:%s", t.Template)
	return b.String()
}

// printOutput writes the JSON of value or the pretty text to ui.
func printOutput(ui cli.Ui, format string, value interface{}, pretty func() string) int { // semscope: allow(NASA-P10-09) the text for the format pretty.
	switch format {
	case PrettyFormat:
		ui.Info(pretty())
	case JSONFormat:
		b, err := json.MarshalIndent(value, "", "    ")
		if err != nil {
			ui.Error(fmt.Sprintf("Failed to marshal templated policies: %v", err))
			return 1
		}
		ui.Info(string(b))
	default:
		ui.Error(fmt.Sprintf("unknown format: %s", format))
		return 1
	}
	return 0
}
