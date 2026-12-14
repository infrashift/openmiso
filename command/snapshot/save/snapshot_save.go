// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package save contains the "miso snapshot save" command. The command gets a
// snapshot from the servers, verifies it and writes it to a file.
package save

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/rboyer/safeio"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/snapshot"
)

// New returns the "miso snapshot save" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// cmd is the "miso snapshot save" command.
type cmd struct {
	UI                 cli.Ui
	flags              *flag.FlagSet
	http               *flags.HTTPFlags
	help               string
	appendFileNameFlag flags.StringValue
}

func (c *cmd) getAppendFileNameFlag() *flag.FlagSet {
	flagSet := flag.NewFlagSet("", flag.ContinueOnError)
	flagSet.Var(&c.appendFileNameFlag, "append-filename", "Append filename flag supports the following "+
		"comma-separated arguments. 1. version, 2. dc. It appends these values to the filename provided in the command")
	return flagSet
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.getAppendFileNameFlag())
	c.help = flags.Usage(help, c.flags)
}

// Run gets a snapshot from the servers and writes it to the file. The command
// writes the data to a temporary file first and verifies it. Only a verified
// snapshot gets the name of the file.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	file, ok := c.fileArg()
	if !ok {
		return 1
	}

	// Make the HTTP client. Examine the error before the first use of the
	// client, because the client is nil when the error is not nil.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	file, ok = c.appendFileName(client, file)
	if !ok {
		return 1
	}

	return c.save(client, file)
}

// fileArg returns the FILE argument. It shows an error and returns false
// when the number of arguments is not 1.
func (c *cmd) fileArg() (string, bool) {
	args := c.flags.Args()
	switch len(args) {
	case 0:
		c.UI.Error("Missing FILE argument")
		return "", false
	case 1:
		return args[0], true
	default:
		c.UI.Error(fmt.Sprintf("Too many arguments (expected 1, got %d)", len(args)))
		return "", false
	}
}

// appendFileName adds the values of the -append-filename flag to the name
// of the file, before the extension. It shows an error and returns false
// when a request to the agent fails.
func (c *cmd) appendFileName(client *api.Client, file string) (string, bool) {
	value := c.appendFileNameFlag.String()
	if value == "" {
		return file, true
	}
	appendFileNameFlags := strings.Split(value, ",")

	fileExt := filepath.Ext(file)
	fileNameWithoutExt := strings.TrimSuffix(file, fileExt)

	if slices.Contains(appendFileNameFlags, "version") {
		version, ok := c.leaderVersion(client)
		if !ok {
			return "", false
		}
		fileNameWithoutExt = fileNameWithoutExt + "-" + version
	}

	if slices.Contains(appendFileNameFlags, "dc") {
		datacenter, found, ok := c.datacenter(client)
		if !ok {
			return "", false
		}
		if found {
			fileNameWithoutExt = fileNameWithoutExt + "-" + datacenter
		}
	}

	// Add the extension again.
	return fileNameWithoutExt + fileExt, true
}

// leaderVersion returns the version of the leader server. It shows an error
// and returns false when the request fails.
func (c *cmd) leaderVersion(client *api.Client) (string, bool) {
	operatorHealthResponse, err := client.Operator().AutopilotServerHealth(nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error fetching version of OpenMiso agent Leader: %s", err))
		return "", false
	}
	for i := range operatorHealthResponse.Servers {
		if operatorHealthResponse.Servers[i].Leader {
			return operatorHealthResponse.Servers[i].Version, true
		}
	}
	return "", true
}

// datacenter returns the datacenter of the agent. The found value is false
// when the agent configuration has no datacenter string. The function shows
// an error and returns false for ok when the request fails.
func (c *cmd) datacenter(client *api.Client) (datacenter string, found, ok bool) {
	agentSelfResponse, err := client.Agent().Self()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent and fetching datacenter/version: %s", err))
		return "", false, false
	}
	config, hasConfig := agentSelfResponse["Config"]
	if !hasConfig {
		return "", false, true
	}
	datacenter, found = config["Datacenter"].(string)
	return datacenter, found, true
}

// save gets the snapshot from the servers and writes it to the file. It
// returns the exit code of the command.
func (c *cmd) save(client *api.Client, file string) int {
	snap, qm, err := client.Snapshot().Save(&api.QueryOptions{
		AllowStale: c.http.Stale(),
	})
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error saving snapshot: %s", err))
		return 1
	}
	defer func() {
		// The command verifies the data that it read. A close error of the
		// response body cannot make a bad snapshot look good.
		_ = snap.Close() //nolint:errcheck // the command verifies the data that it read. semscope: allow(NASA-P10-07) the command verifies the data that it read.
	}()

	// Write the data to the unverified file first. The safeio package syncs
	// the file to the disk before it gives the file its name.
	unverifiedFile := file + ".unverified"
	if _, err := safeio.WriteToFile(snap, unverifiedFile, 0o600); err != nil {
		c.UI.Error(fmt.Sprintf("Error writing unverified snapshot file: %s", err))
		return 1
	}
	defer c.removeUnverified(unverifiedFile)

	if !c.verify(unverifiedFile) {
		return 1
	}

	// Give the verified file its name. The safeio package syncs the
	// directory after the rename.
	if err := safeio.Rename(unverifiedFile, file); err != nil {
		c.UI.Error(fmt.Sprintf("Error renaming %q to %q: %v", unverifiedFile, file, err))
		return 1
	}

	c.UI.Info(fmt.Sprintf("Saved and verified snapshot to index %d", qm.LastIndex))
	return 0
}

// removeUnverified removes the unverified file. After a good rename, the file
// does not exist, and the function does nothing. It shows an error when a
// file with bad data stays on the disk.
func (c *cmd) removeUnverified(unverifiedFile string) {
	err := os.Remove(unverifiedFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.UI.Error(fmt.Sprintf("Error removing unverified snapshot file: %s", err))
	}
}

// verify reads the file back and verifies the snapshot in it. It shows an
// error and returns false when the snapshot is not good.
func (c *cmd) verify(unverifiedFile string) bool {
	f, err := os.Open(unverifiedFile) //nolint:gosec // G304: the operator gives the path of the snapshot file.
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error opening snapshot file for verify: %s", err))
		return false
	}
	if _, err := snapshot.Verify(f); err != nil {
		_ = f.Close() //nolint:errcheck // the verify error is the important error. semscope: allow(NASA-P10-07) the verify error is the important error.
		c.UI.Error(fmt.Sprintf("Error verifying snapshot file: %s", err))
		return false
	}
	if err := f.Close(); err != nil {
		c.UI.Error(fmt.Sprintf("Error closing snapshot file after verify: %s", err))
		return false
	}
	return true
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Saves snapshot of OpenMiso server state"

const help = `
Usage: miso snapshot save [options] FILE

  Retrieves an atomic, point-in-time snapshot of the state of the OpenMiso servers
  which includes key/value entries, service catalog, prepared queries, sessions,
  and ACLs.

  If ACLs are enabled, a management token must be supplied in order to perform
  snapshot operations.

  To create a snapshot from the leader server and save it to "backup.snap":

    $ miso snapshot save backup.snap

  To create a potentially stale snapshot from any available server (useful if no
  leader is available):

    $ miso snapshot save -stale backup.snap

  For a full list of options and examples, please see the OpenMiso documentation.
`
