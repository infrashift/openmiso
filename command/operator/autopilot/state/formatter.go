// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package state contains the "miso operator autopilot state" command. It
// shows the current Autopilot state in a pretty or a JSON format.
package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/infrashift/openmiso/api"
)

// The output formats of the command.
const (
	// PrettyFormat is the format for persons to read.
	PrettyFormat string = "pretty"
	// JSONFormat is the JSON format of the API.
	JSONFormat string = "json"
)

// Formatter defines methods provided by an autopilot state output formatter
type Formatter interface {
	FormatState(state *api.AutopilotState) (string, error)
}

// GetSupportedFormats returns supported formats
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// NewFormatter returns the Formatter for format. It returns an error for an
// unknown format.
func NewFormatter(format string) (formatter Formatter, err error) {
	switch format {
	case PrettyFormat:
		formatter = newPrettyFormatter()
	case JSONFormat:
		formatter = newJSONFormatter()
	default:
		err = fmt.Errorf("unknown format: %s", format)
	}

	return formatter, err
}

func newPrettyFormatter() Formatter {
	return &prettyFormatter{}
}

type prettyFormatter struct{}

func outputStringSlice(buffer *bytes.Buffer, indent string, values []string) {
	for _, val := range values {
		fmt.Fprintf(buffer, "%s%s\n", indent, val)
	}
}

type mapOutput struct {
	key   string
	value string
}

// writeSorted writes the value of each output to buffer, in the order of
// the keys.
func writeSorted(buffer *bytes.Buffer, outputs []mapOutput) {
	sort.Slice(outputs, func(i, j int) bool {
		return outputs[i].key < outputs[j].key
	})

	for _, output := range outputs {
		buffer.WriteString(output.value)
	}
}

func formatServer(srv *api.AutopilotServer) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "   %s\n", srv.ID)
	fmt.Fprintf(&buffer, "      Name:            %s\n", srv.Name)
	fmt.Fprintf(&buffer, "      Address:         %s\n", srv.Address)
	fmt.Fprintf(&buffer, "      Version:         %s\n", srv.Version)
	fmt.Fprintf(&buffer, "      Status:          %s\n", srv.Status)
	fmt.Fprintf(&buffer, "      Node Type:       %s\n", srv.NodeType)
	fmt.Fprintf(&buffer, "      Node Status:     %s\n", srv.NodeStatus)
	fmt.Fprintf(&buffer, "      Healthy:         %t\n", srv.Healthy)
	fmt.Fprintf(&buffer, "      Last Contact:    %s\n", srv.LastContact.String())
	fmt.Fprintf(&buffer, "      Last Term:       %d\n", srv.LastTerm)
	fmt.Fprintf(&buffer, "      Last Index:      %d\n", srv.LastIndex)
	if srv.ReadReplica {
		fmt.Fprintf(&buffer, "      Read Replica:    %t\n", srv.ReadReplica)
	}
	if len(srv.Meta) > 0 {
		buffer.WriteString("      Meta\n")
		outputs := make([]mapOutput, 0, len(srv.Meta))
		for k, v := range srv.Meta {
			outputs = append(outputs, mapOutput{key: k, value: fmt.Sprintf("         %q: %q\n", k, v)})
		}
		writeSorted(&buffer, outputs)
	}

	return buffer.String()
}

// FormatState returns the state as text for persons to read.
func (f *prettyFormatter) FormatState(state *api.AutopilotState) (string, error) {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "Healthy:                      %t\n", state.Healthy)
	fmt.Fprintf(&buffer, "Failure Tolerance:            %d\n", state.FailureTolerance)
	fmt.Fprintf(&buffer, "Optimistic Failure Tolerance: %d\n", state.OptimisticFailureTolerance)
	fmt.Fprintf(&buffer, "Leader:                       %s\n", state.Leader)
	buffer.WriteString("Voters:\n")
	outputStringSlice(&buffer, "   ", state.Voters)

	if len(state.ReadReplicas) > 0 {
		buffer.WriteString("Read Replicas:\n")
		outputStringSlice(&buffer, "   ", state.ReadReplicas)
	}

	writeServers(&buffer, state.Servers)

	return buffer.String(), nil
}

// writeServers writes the servers to buffer, sorted by ID.
func writeServers(buffer *bytes.Buffer, servers map[string]api.AutopilotServer) {
	buffer.WriteString("Servers:\n")
	outputs := make([]mapOutput, 0, len(servers))
	for id := range servers {
		srv := servers[id]
		outputs = append(outputs, mapOutput{key: id, value: formatServer(&srv)})
	}
	writeSorted(buffer, outputs)
}

func newJSONFormatter() Formatter {
	return &jsonFormatter{}
}

type jsonFormatter struct{}

// FormatState returns the state as indented JSON.
func (f *jsonFormatter) FormatState(state *api.AutopilotState) (string, error) {
	b, err := json.MarshalIndent(state, "", "    ")
	if err != nil {
		return "", fmt.Errorf("json marshal: %w", err)
	}
	return string(b), nil
}
