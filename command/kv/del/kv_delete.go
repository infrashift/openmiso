// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package del holds the "miso kv delete" command.
package del

import (
	"flag"
	"fmt"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso kv delete" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI          cli.Ui
	flags       *flag.FlagSet
	http        *flags.HTTPFlags
	help        string
	cas         bool
	modifyIndex uint64
	recurse     bool
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.cas, "cas", false,
		"Perform a Check-And-Set operation. Specifying this value also requires "+
			"the -modify-index flag to be set. The default value is false.")
	c.flags.Uint64Var(&c.modifyIndex, "modify-index", 0,
		"Unsigned integer representing the ModifyIndex of the key. This is "+
			"used in combination with the -cas flag.")
	c.flags.BoolVar(&c.recurse, "recurse", false,
		"Recursively delete all keys with the path. The default value is false.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run runs the command and returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	key, ok := c.keyFromArgs(c.flags.Args())
	if !ok || !c.validFlags(key) {
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	switch {
	case c.recurse:
		return c.deleteTree(client.KV(), key)
	case c.cas:
		return c.deleteCAS(client.KV(), key)
	default:
		if _, err := client.KV().Delete(key, nil); err != nil {
			c.UI.Error(fmt.Sprintf("Error deleting key %s: %s", key, err))
			return 1
		}

		c.UI.Info(fmt.Sprintf("Success! Deleted key: %s", key))
		return 0
	}
}

// keyFromArgs returns the key from the arguments. It removes one slash at
// the start, because a key cannot start with a slash. If the arguments are
// not correct, it shows an error and returns false.
func (c *cmd) keyFromArgs(args []string) (key string, ok bool) {
	switch len(args) {
	case 0:
		return "", true
	case 1:
		return strings.TrimPrefix(args[0], "/"), true
	default:
		c.UI.Error(fmt.Sprintf("Too many arguments (expected 1, got %d)", len(args)))
		return "", false
	}
}

// validFlags makes sure that the key and the flags agree. If they do not
// agree, it shows an error and returns false.
func (c *cmd) validFlags(key string) bool {
	// An empty key is an error, but not for a recursive delete.
	if key == "" && !c.recurse {
		c.UI.Error("Error! Missing KEY argument")
		return false
	}

	// A CAS operation must have a ModifyIndex.
	if c.cas && c.modifyIndex == 0 {
		c.UI.Error("Cannot delete a key that does not exist. Provide a -modify-index greater than 0.")
		return false
	}

	// A ModifyIndex is not possible without a CAS operation.
	if c.modifyIndex != 0 && !c.cas {
		c.UI.Error("Cannot specify -modify-index without -cas!")
		return false
	}

	// A CAS operation and a recursive delete cannot occur in the same call.
	if c.recurse && c.cas {
		c.UI.Error("Cannot specify both -cas and -recurse!")
		return false
	}
	return true
}

// deleteTree deletes all keys that start with the prefix.
func (c *cmd) deleteTree(kv *api.KV, prefix string) int {
	if _, err := kv.DeleteTree(prefix, nil); err != nil {
		c.UI.Error(fmt.Sprintf("Error! Did not delete prefix %s: %s", prefix, err))
		return 1
	}

	c.UI.Info(fmt.Sprintf("Success! Deleted keys with prefix: %s", prefix))
	return 0
}

// deleteCAS deletes the key only if its ModifyIndex is the `-modify-index`
// value.
func (c *cmd) deleteCAS(kv *api.KV, key string) int {
	pair := &api.KVPair{
		Key:         key,
		ModifyIndex: c.modifyIndex,
	}

	success, _, err := kv.DeleteCAS(pair, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error! Did not delete key %s: %s", key, err))
		return 1
	}
	if !success {
		c.UI.Error(fmt.Sprintf("Error! Did not delete key %s: CAS failed", key))
		return 1
	}

	c.UI.Info(fmt.Sprintf("Success! Deleted key: %s", key))
	return 0
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Removes data from the KV store"
	help     = `
Usage: miso kv delete [options] KEY_OR_PREFIX

  Removes the value from OpenMiso's key-value store at the given path. If no
  key exists at the path, no action is taken.

  To delete the value for the key named "foo" in the key-value store:

      $ miso kv delete foo

  To delete all keys which start with "foo", specify the -recurse option:

      $ miso kv delete -recurse foo

  This will delete the keys named "foo", "food", and "foo/bar/zip" if they
  existed.
`
)
