// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package namespace holds the "miso namespace" command and the output
// formats of its subcommands (ADR-0024).
package namespace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// The output formats of the namespace subcommands.
const (
	// FormatJSON is the JSON output format.
	FormatJSON = "json"
	// FormatPretty is the text output format for persons.
	FormatPretty = "pretty"
)

// FormatIsValid returns true when f is the name of an output format.
func FormatIsValid(f string) bool {
	return f == FormatPretty || f == FormatJSON
}

// FormatHelp is the help text of the -format flag.
const FormatHelp = "The output format. It is \"pretty\" or \"json\"."

// FormatNamespace gives the text of ns in the output format.
func FormatNamespace(ns *api.Namespace, format string) (string, error) {
	if format == FormatJSON {
		out, err := json.MarshalIndent(ns, "", "  ")
		return string(out), err
	}
	rows := []string{"Name:\t" + ns.Name, "Description:\t" + ns.Description}
	if ns.ACLs != nil {
		rows = append(rows,
			"Policy defaults:\t"+formatLinks(ns.ACLs.PolicyDefaults),
			"Role defaults:\t"+formatLinks(ns.ACLs.RoleDefaults))
	}
	keys := make([]string, 0, len(ns.Meta))
	for k := range ns.Meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rows = append(rows, fmt.Sprintf("Meta %s:\t%s", k, ns.Meta[k]))
	}
	if ns.DeletedAt != nil {
		rows = append(rows, "Deleted at:\t"+ns.DeletedAt.Format(time.RFC3339))
	}
	rows = append(rows,
		fmt.Sprintf("Create index:\t%d", ns.CreateIndex),
		fmt.Sprintf("Modify index:\t%d", ns.ModifyIndex))

	var buf bytes.Buffer
	w := tabwriter.NewWriter(&buf, 0, 2, 2, ' ', 0)
	if _, err := io.WriteString(w, strings.Join(rows, "\n")+"\n"); err != nil {
		return "", err
	}
	if err := w.Flush(); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// FormatNamespaceList gives the text of the namespaces in the output
// format.
func FormatNamespaceList(list []*api.Namespace, format string) (string, error) {
	if format == FormatJSON {
		out, err := json.MarshalIndent(list, "", "  ")
		return string(out), err
	}
	parts := make([]string, 0, len(list))
	for _, ns := range list {
		text, err := FormatNamespace(ns, format)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n"), nil
}

// formatLinks gives the names of the links, with the ID of each link.
func formatLinks(links []api.ACLLink) string {
	parts := make([]string, 0, len(links))
	for _, l := range links {
		parts = append(parts, fmt.Sprintf("%s (%s)", l.Name, l.ID))
	}
	return strings.Join(parts, ", ")
}

// New returns the "miso namespace" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso namespace" command.
type cmd struct{}

// Run shows the help.
func (c *cmd) Run(_ []string) int {
	return cli.RunResultHelp
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(help, nil)
}

const synopsis = "Create and manage the namespaces"

const help = `
Usage: miso namespace <subcommand> [options] [args]

  This command has subcommands to manage the namespaces. A namespace
  isolates the services, the KV entries and the ACL data of a team.

  Create a namespace:

    $ miso namespace create -name team-a -description "Team A"

  Change the description of a namespace:

    $ miso namespace update -name team-a -description "Team A services"

  Create or replace a namespace from a CUE or JSON file:

    $ miso namespace write team-a.cue

  Show a namespace:

    $ miso namespace read -name team-a

  List the namespaces:

    $ miso namespace list

  Delete a namespace and its data:

    $ miso namespace delete -name team-a

  For more examples, ask for the help of a subcommand.
`
