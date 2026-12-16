// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package snapshot contains the "miso snapshot" command. Its subcommands
// save, restore and inspect snapshots of the server state.
package snapshot

import (
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso snapshot" command. It only shows the help of its
// subcommands.
func New() *cmd {
	return &cmd{}
}

// cmd is the "miso snapshot" command.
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

const synopsis = "Saves, restores and inspects snapshots of OpenMiso server state"

const help = `
Usage: miso snapshot <subcommand> [options] [args]

  This command has subcommands for saving, restoring, and inspecting the state
  of the OpenMiso servers for disaster recovery. These are atomic, point-in-time
  snapshots which include key/value entries, service catalog, prepared queries,
  sessions, and ACLs.

  If ACLs are enabled, a management token must be supplied in order to perform
  snapshot operations.

  Create a snapshot:

      $ miso snapshot save backup.snap

  Restore a snapshot:

      $ miso snapshot restore backup.snap

  Inspect a snapshot:

      $ miso snapshot inspect backup.snap

  Run an agent that takes a snapshot on a schedule:

      $ miso snapshot agent -config snapshot.cue

  Run a daemon process that locally saves a snapshot every hour (available only in
  OpenMiso Enterprise) :

      $ miso snapshot agent

  For more examples, ask for subcommand help or view the documentation.
`
