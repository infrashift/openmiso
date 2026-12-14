// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package config holds the "miso config" command and the write warnings
// of its subcommands.
package config

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso config" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso config" command.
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

const synopsis = "Interact with OpenMiso's Centralized Configurations"

const help = `
Usage: miso config <subcommand> [options] [args]

  This command has subcommands for interacting with OpenMiso's Centralized
  Configuration system. Here are some simple examples, and more detailed
  examples are available in the subcommands or the documentation.

  Write a config:

    $ miso config write web.serviceconf.cue

  Read a config:

    $ miso config read -kind service-defaults -name web

  List all configs for a type:

    $ miso config list -kind service-defaults

  Delete a config:

    $ miso config delete -kind service-defaults -name web

  For more examples, ask for subcommand help or view the documentation.
`

// The warnings that KindSpecificWriteWarning returns.
//
// TODO(pglass): Remove these warnings when the UI shows the permissive mTLS
// settings.
const (
	// WarningServiceDefaultsPermissiveMTLS is the warning for a
	// service-defaults entry with MutualTLSMode=permissive.
	WarningServiceDefaultsPermissiveMTLS = "MutualTLSMode=permissive is insecure. " +
		"Set to `strict` when your service no longer needs to accept non-mTLS " +
		"traffic. Check `tcp.permissive_public_listener` metrics in Envoy for " +
		"non-mTLS traffic. Refer to OpenMiso documentation for more information."

	// WarningProxyDefaultsPermissiveMTLS is the warning for a proxy-defaults
	// entry with MutualTLSMode=permissive.
	WarningProxyDefaultsPermissiveMTLS = "MutualTLSMode=permissive is insecure. " +
		"To keep your services secure, set MutualTLSMode to `strict` whenever possible " +
		"and override with service-defaults only if necessary. To check which " +
		"service-defaults are currently in permissive mode, run `miso config list " +
		"-kind service-defaults -filter 'MutualTLSMode = \"permissive\"'`."

	// WarningMeshAllowEnablingPermissiveMutualTLS is the warning for a mesh
	// entry with AllowEnablingPermissiveMutualTLS=true.
	WarningMeshAllowEnablingPermissiveMutualTLS = "AllowEnablingPermissiveMutualTLS=true " +
		"allows insecure MutualTLSMode=permissive configurations in the proxy-defaults " +
		"and service-defaults config entries. You can set " +
		"AllowEnablingPermissiveMutualTLS=false at any time to disallow additional " +
		"permissive configurations. To list services in permissive mode, run `miso " +
		"config list -kind service-defaults -filter 'MutualTLSMode = \"permissive\"'`."
)

// KindSpecificWriteWarning returns a warning message for the given config
// entry write. Use it to tell the user about settings that are not
// recommended when they read or write config entries with the CLI.
//
// Do not return a warning on default or zero values. The command parses the
// config entry before this function gets it. So this function cannot find
// the difference between an absent field and a zero value. A warning on a
// zero value then shows on each call.
func KindSpecificWriteWarning(reqEntry api.ConfigEntry) string {
	switch req := reqEntry.(type) {
	case *api.ServiceConfigEntry:
		if req.MutualTLSMode == api.MutualTLSModePermissive {
			return WarningServiceDefaultsPermissiveMTLS
		}
	case *api.ProxyConfigEntry:
		if req.MutualTLSMode == api.MutualTLSModePermissive {
			return WarningProxyDefaultsPermissiveMTLS
		}
	case *api.MeshConfigEntry:
		if req.AllowEnablingPermissiveMutualTLS {
			return WarningMeshAllowEnablingPermissiveMutualTLS
		}
	}
	return ""
}
