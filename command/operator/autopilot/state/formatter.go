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

func formatZone(zoneName string, zone *api.AutopilotZone) string {
	var buffer bytes.Buffer

	fmt.Fprintf(&buffer, "   %s:\n", zoneName)
	fmt.Fprintf(&buffer, "      Failure Tolerance: %d\n", zone.FailureTolerance)
	buffer.WriteString("      Voters:\n")
	outputStringSlice(&buffer, "         ", zone.Voters)
	buffer.WriteString("      Servers:\n")
	outputStringSlice(&buffer, "         ", zone.Servers)

	return buffer.String()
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
	if srv.RedundancyZone != "" {
		fmt.Fprintf(&buffer, "      Redundancy Zone: %s\n", srv.RedundancyZone)
	}
	if srv.UpgradeVersion != "" {
		fmt.Fprintf(&buffer, "      Upgrade Version: %s\n", srv.UpgradeVersion)
	}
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

	writeZones(&buffer, state.RedundancyZones)
	if state.Upgrade != nil {
		writeUpgrade(&buffer, state.Upgrade)
	}
	writeServers(&buffer, state.Servers)

	return buffer.String(), nil
}

// writeZones writes the redundancy zones to buffer, sorted by name. It
// writes nothing if there are no zones.
func writeZones(buffer *bytes.Buffer, zones map[string]api.AutopilotZone) {
	if len(zones) == 0 {
		return
	}

	buffer.WriteString("Redundancy Zones:\n")
	outputs := make([]mapOutput, 0, len(zones))
	for zoneName := range zones {
		zone := zones[zoneName]
		outputs = append(outputs, mapOutput{key: zoneName, value: formatZone(zoneName, &zone)})
	}
	writeSorted(buffer, outputs)
}

// writeOptionalList writes the title and the values to buffer. It writes
// nothing if values is empty.
func writeOptionalList(buffer *bytes.Buffer, title string, values []string) {
	if len(values) == 0 {
		return
	}
	buffer.WriteString(title)
	outputStringSlice(buffer, "      ", values)
}

// writeUpgrade writes the status of the upgrade to buffer.
func writeUpgrade(buffer *bytes.Buffer, u *api.AutopilotUpgrade) {
	buffer.WriteString("Upgrade:\n")
	fmt.Fprintf(buffer, "   Status:         %s\n", u.Status)
	fmt.Fprintf(buffer, "   Target Version: %s\n", u.TargetVersion)
	writeOptionalList(buffer, "   Target Version Voters:\n", u.TargetVersionVoters)
	writeOptionalList(buffer, "   Target Version Non-Voters:\n", u.TargetVersionNonVoters)
	writeOptionalList(buffer, "   Target Version ReadReplicas:\n", u.TargetVersionReadReplicas)
	writeOptionalList(buffer, "   Other Version Voters:\n", u.OtherVersionVoters)
	writeOptionalList(buffer, "   Other Version Non-Voters:\n", u.OtherVersionNonVoters)
	writeOptionalList(buffer, "   Other Version ReadReplicas:\n", u.OtherVersionReadReplicas)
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
