// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package create holds the "miso intention create" command.
package create

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/command/intention"
)

// New returns the "miso intention create" command.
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

	// flags
	flagAllow   bool
	flagDeny    bool
	flagFile    bool
	flagReplace bool
	flagMeta    map[string]string

	// testStdin is the input for the tests.
	testStdin io.Reader
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.flagAllow, "allow", false,
		"Create an intention that allows when matched.")
	c.flags.BoolVar(&c.flagDeny, "deny", false,
		"Create an intention that denies when matched.")
	c.flags.BoolVar(&c.flagFile, "file", false,
		"Read intention data from one or more files.")
	c.flags.BoolVar(&c.flagReplace, "replace", false,
		"Replace matching intentions.")
	c.flags.Var((*flags.FlagMapValue)(&c.flagMeta), "meta",
		"Metadata to set on the intention, formatted as key=value. This flag "+
			"may be specified multiple times to set multiple meta fields.")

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

	// The default action is allow.
	if !c.flagAllow && !c.flagDeny {
		c.flagAllow = true
	}

	// The two flags together are an error.
	if c.flagAllow && c.flagDeny {
		c.UI.Error("Only one of -allow or -deny may be specified.")
		return 1
	}

	ixns, ok := c.ixnsFromArgs(c.flags.Args())
	if !ok {
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	for _, ixn := range ixns {
		if !c.createOne(client.Connect(), ixn) {
			return 1
		}
	}

	return 0
}

// createOne creates one intention. With the `-replace` flag, it replaces
// the intention that has the same source and destination. If an operation
// fails, it shows an error and returns false.
func (c *cmd) createOne(connect *api.Connect, ixn *api.Intention) bool {
	if c.flagReplace {
		replaced, ok := c.replaceOne(connect, ixn)
		if !ok || replaced {
			return ok
		}
	}

	//nolint:staticcheck // SA1019: the old API fails on a duplicate intention. IntentionUpsert does not fail.
	if _, _, err := connect.IntentionCreate(ixn, nil); err != nil {
		c.UI.Error(fmt.Sprintf("Error creating intention %q: %s", ixn, err))
		return false
	}

	c.UI.Output(fmt.Sprintf("Created: %s", ixn))
	return true
}

// replaceOne updates the intention that has the same source and
// destination as ixn. If no such intention exists, replaced is false. If an
// operation fails, it shows an error and ok is false.
func (c *cmd) replaceOne(connect *api.Connect, ixn *api.Intention) (replaced, ok bool) {
	src, dst := intention.FormatSource(ixn), intention.FormatDestination(ixn)
	oldIxn, _, err := connect.IntentionGetExact(src, dst, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf(
			"Error looking up intention for replacement with source %q "+
				"and destination %q: %s", src, dst, err))
		return false, false
	}
	if oldIxn == nil {
		return false, true
	}

	// Use the ID of the old intention to write over it.
	ixn.ID = oldIxn.ID

	//nolint:staticcheck // SA1019: the update keeps the ID of the old intention.
	if _, err := connect.IntentionUpdate(ixn, nil); err != nil {
		c.UI.Error(fmt.Sprintf(
			"Error replacing intention with source %q "+
				"and destination %q: %s", src, dst, err))
		return false, false
	}
	return true, true
}

// ixnsFromArgs returns the intentions to create from the arguments and the
// flags. With the `-file` flag, it reads the intentions from files. If the
// arguments are not correct, it shows an error and returns false.
func (c *cmd) ixnsFromArgs(args []string) ([]*api.Intention, bool) {
	if c.flagFile {
		ixns, err := c.ixnsFromFiles(args)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error: %s", err))
			return nil, false
		}
		return ixns, true
	}

	if len(args) != 2 {
		c.UI.Error("Error: Must specify two arguments: source and destination")
		return nil, false
	}

	srcName, srcNS, srcPart, err := intention.ParseIntentionTarget(args[0])
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error: Invalid intention source: %v", err))
		return nil, false
	}

	dstName, dstNS, dstPart, err := intention.ParseIntentionTarget(args[1])
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error: Invalid intention destination: %v", err))
		return nil, false
	}

	return []*api.Intention{{
		SourcePartition:      srcPart,
		SourceNS:             srcNS,
		SourceName:           srcName,
		DestinationPartition: dstPart,
		DestinationNS:        dstNS,
		DestinationName:      dstName,
		SourceType:           api.IntentionSourceConsul,
		Action:               c.ixnAction(),
		Meta:                 c.flagMeta,
	}}, true
}

// ixnsFromFiles reads one intention from each file.
func (c *cmd) ixnsFromFiles(args []string) ([]*api.Intention, error) {
	result := make([]*api.Intention, 0, len(args))
	for _, path := range args {
		ixn, err := c.ixnFromFile(path)
		if err != nil {
			return nil, err
		}

		result = append(result, ixn)
	}

	return result, nil
}

// ixnFromFile reads one intention from the file. The path "-" reads the
// intention from stdin.
func (c *cmd) ixnFromFile(path string) (*api.Intention, error) {
	if path == "-" {
		return decodeIntention(c.stdin(), path)
	}

	f, err := os.Open(path) //nolint:gosec // G304: the user names the file to read.
	if err != nil {
		return nil, err
	}

	ixn, err := decodeIntention(f, path)
	if joined := errors.Join(err, f.Close()); joined != nil {
		return nil, joined
	}
	return ixn, nil
}

// stdin returns the input for the "-" path.
func (c *cmd) stdin() io.Reader {
	if c.testStdin != nil {
		return c.testStdin
	}
	return os.Stdin
}

// decodeIntention decodes one JSON intention from r. The name identifies
// the input in the error text.
func decodeIntention(r io.Reader, name string) (*api.Intention, error) {
	var ixn api.Intention
	if err := json.NewDecoder(r).Decode(&ixn); err != nil {
		return nil, err
	}

	if len(ixn.Permissions) > 0 {
		return nil, fmt.Errorf("cannot create L7 intention from file %q using this CLI; use 'miso config write' instead", name)
	}

	return &ixn, nil
}

// ixnAction returns the api.IntentionAction based on the flag set.
func (c *cmd) ixnAction() api.IntentionAction {
	if c.flagAllow {
		return api.IntentionActionAllow
	}

	return api.IntentionActionDeny
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Create intentions for service connections."
	help     = `
Usage: miso intention create [options] SRC DST
Usage: miso intention create [options] -file FILE...

  Create one or more intentions. The data can be specified as a single
  source and destination pair or via a set of files when the "-file" flag
  is specified.

      $ miso intention create web db

  To consume data from a set of files:

      $ miso intention create -file one.json two.json

  When specifying the "-file" flag, "-" may be used once to read from stdin:

      $ echo "{ ... }" | miso intention create -file -

  An "allow" intention is created by default (allowlist). To create a
  "deny" intention, the "-deny" flag should be specified.

  If a conflicting intention is found, creation will fail. To replace any
  conflicting intentions, specify the "-replace" flag. This will replace any
  conflicting intentions with the intention specified in this command.
  Metadata and any other fields of the previous intention will not be
  preserved.

  Additional flags and more advanced use cases are detailed below.
`
)
