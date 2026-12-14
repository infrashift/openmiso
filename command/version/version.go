// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package version contains the "miso version" command. It shows the version of the binary and the protocol.
package version

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/version"
)

// New returns the "miso version" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	format string
	help   string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(
		&c.format,
		"format",
		PrettyFormat,
		fmt.Sprintf("Output format {%s}", strings.Join(GetSupportedFormats(), "|")))
	c.help = flags.Usage(help, c.flags)
}

// RPCVersionInfo gives the RPC protocol versions of the agent.
type RPCVersionInfo struct {
	Default int
	Min     int
	Max     int
}

// Info gives the version information that the command writes.
type Info struct {
	HumanVersion string `json:"-"`
	Version      string
	Revision     string
	Prerelease   string
	FIPS         string `json:",omitempty"`
	BuildDate    time.Time
	RPC          RPCVersionInfo
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	formatter, err := NewFormatter(c.format)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	// Parse the build date here. The smoke tests use the version command, and
	// they must fail early.
	buildDate, err := time.Parse(time.RFC3339, version.BuildDate)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	out, err := formatter.Format(&Info{
		HumanVersion: version.GetHumanVersion(),
		Version:      version.Version,
		Revision:     version.GitCommit,
		Prerelease:   version.VersionPrerelease,
		BuildDate:    buildDate,
		FIPS:         version.GetFIPSInfo(),
		RPC: RPCVersionInfo{
			Default: consul.DefaultRPCProtocol,
			Min:     int(consul.ProtocolVersionMin),
			Max:     consul.ProtocolVersionMax,
		},
	})
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}
	c.UI.Output(out)
	return 0
}

func (c *cmd) Synopsis() string {
	return "Prints the OpenMiso version"
}

func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const help = `
Usage: miso version [options]
`
