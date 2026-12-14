// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package delete holds the "miso config delete" command.
package delete

import (
	"flag"
	"fmt"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/helpers"
)

// New returns the "miso config delete" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	kind        string
	name        string
	cas         bool
	modifyIndex uint64
	filename    string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.flags.StringVar(&c.filename, "filename", "", "The filename of the config entry to delete")
	c.flags.StringVar(&c.kind, "kind", "", "The kind of configuration to delete.")
	c.flags.StringVar(&c.name, "name", "", "The name of configuration to delete.")
	c.flags.BoolVar(&c.cas, "cas", false,
		"Perform a Check-And-Set operation. Specifying this value also "+
			"requires the -modify-index flag to be set. The default value "+
			"is false.")
	c.flags.Uint64Var(&c.modifyIndex, "modify-index", 0,
		"Unsigned integer representing the ModifyIndex of the config entry. "+
			"This is used in combination with the -cas flag.")
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run deletes one config entry. The -kind and -name flags or the -filename
// file identify the entry.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	if msg := c.argsError(); msg != "" {
		c.UI.Error(msg)
		return 1
	}

	kind, name, ok := c.target()
	if !ok {
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	entries := client.ConfigEntries()

	var deleted bool
	if c.cas {
		deleted, _, err = entries.DeleteCAS(kind, name, c.modifyIndex, nil)
	} else {
		_, err = entries.Delete(kind, name, nil)
		deleted = err == nil
	}

	if err != nil {
		c.UI.Error(fmt.Sprintf("Error deleting config entry %s/%s: %v", kind, name, err))
		return 1
	}

	if !deleted {
		c.UI.Error(fmt.Sprintf("Config entry not deleted: %s/%s", kind, name))
		return 1
	}

	c.UI.Info(fmt.Sprintf("Config entry deleted: %s/%s", kind, name))
	return 0
}

// target returns the kind and the name of the config entry to delete. With
// -filename it reads them from the file. It shows an error and returns
// false when it cannot read or decode the file.
func (c *cmd) target() (kind, name string, ok bool) {
	if c.filename == "" {
		return c.kind, c.name, true
	}
	data, err := helpers.LoadDataSourceNoRaw(c.filename, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to load data: %v", err))
		return "", "", false
	}
	entry, err := helpers.ParseConfigEntry(data)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to decode config entry input: %v", err))
		return "", "", false
	}
	return entry.GetKind(), entry.GetName(), true
}

// argsError returns the error text for flags that are not valid. It
// returns an empty string when the flags are valid.
func (c *cmd) argsError() string {
	noFile := c.filename == ""
	switch {
	case !noFile && (c.kind != "" || c.name != ""):
		return "filename can't be used with kind or name"
	case noFile && c.kind == "" && c.name == "":
		return "Must specify the -kind or -filename parameter"
	case noFile && c.kind == "":
		return "Must specify the -kind parameter"
	case noFile && c.name == "":
		return "Must specify the -name parameter"
	case c.cas && c.modifyIndex == 0:
		return "Must specify a -modify-index greater than 0 with -cas"
	case c.modifyIndex != 0 && !c.cas:
		return "Cannot specify -modify-index without -cas"
	}
	return ""
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return flags.Usage(c.help, nil)
}

const (
	synopsis = "Delete a centralized config entry"
	help     = `
Usage: miso config delete [options] ([-kind <config kind> -name <config name>] | [-filename FILENAME])

  Deletes the configuration entry specified by the kind and name.

  Example:

    $ miso config delete -kind service-defaults -name web
    $ miso config delete -filename service-defaults-web.cue
`
)
