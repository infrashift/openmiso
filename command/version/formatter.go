// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package version

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// The output formats of the version command.
const (
	PrettyFormat string = "pretty"
	JSONFormat   string = "json"
)

// Formatter writes the version information in an output format.
type Formatter interface {
	Format(info *Info) (string, error)
}

// GetSupportedFormats returns the supported output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

// NewFormatter returns the Formatter of the output format format.
func NewFormatter(format string) (Formatter, error) {
	switch format {
	case PrettyFormat:
		return newPrettyFormatter(), nil
	case JSONFormat:
		return newJSONFormatter(), nil
	default:
		return nil, fmt.Errorf("unknown format: %s", format)
	}
}

// prettyFormatter writes the version information as text.
type prettyFormatter struct{}

// newPrettyFormatter returns the Formatter of the pretty format.
func newPrettyFormatter() Formatter {
	return &prettyFormatter{}
}

// Format writes the version information as text.
func (*prettyFormatter) Format(info *Info) (string, error) {
	var buffer bytes.Buffer
	fmt.Fprintf(&buffer, "OpenMiso v%s\n", info.HumanVersion)
	if info.Revision != "" {
		fmt.Fprintf(&buffer, "Revision %s\n", info.Revision)
	}

	fmt.Fprintf(&buffer, "Build Date %s\n", info.BuildDate.Format(time.RFC3339))

	if info.FIPS != "" {
		fmt.Fprintf(&buffer, "FIPS: %s\n", info.FIPS)
	}

	var supplement string
	if info.RPC.Default < info.RPC.Max {
		supplement = fmt.Sprintf(" (agent will automatically use protocol >%d when speaking to compatible agents)",
			info.RPC.Default)
	}
	fmt.Fprintf(&buffer, "Protocol %d spoken by default, understands %d to %d%s\n",
		info.RPC.Default, info.RPC.Min, info.RPC.Max, supplement)

	return buffer.String(), nil
}

// jsonFormatter writes the version information as indented JSON.
type jsonFormatter struct{}

// newJSONFormatter returns the Formatter of the JSON format.
func newJSONFormatter() Formatter {
	return &jsonFormatter{}
}

// Format writes the version information as JSON.
func (*jsonFormatter) Format(info *Info) (string, error) {
	b, err := json.MarshalIndent(info, "", "   ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal version info: %w", err)
	}
	return string(b), nil
}
