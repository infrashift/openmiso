// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package get holds the "miso kv get" command.
package get

import (
	"bytes"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso kv get" command.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI           cli.Ui
	flags        *flag.FlagSet
	http         *flags.HTTPFlags
	help         string
	base64encode bool
	detailed     bool
	keys         bool
	recurse      bool
	separator    string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.base64encode, "base64", false,
		"Base64 encode the value. The default value is false.")
	c.flags.BoolVar(&c.detailed, "detailed", false,
		"Provide additional metadata about the key in addition to the value such "+
			"as the ModifyIndex and any flags that may have been set on the key. "+
			"The default value is false.")
	c.flags.BoolVar(&c.keys, "keys", false,
		"List keys which start with the given prefix, but not their values. "+
			"This is especially useful if you only need the key names themselves. "+
			"This option is commonly combined with the -separator option. The default "+
			"value is false.")
	c.flags.BoolVar(&c.recurse, "recurse", false,
		"Recursively look at all keys prefixed with the given path. The default "+
			"value is false.")
	c.flags.StringVar(&c.separator, "separator", "/",
		"String to use as a separator between keys. The default value is \"/\", "+
			"but this option is only taken into account when paired with the -keys flag.")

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
	if !ok {
		return 1
	}

	// An empty key is an error, but not for a recursive or a key-based lookup.
	if key == "" && !c.recurse && !c.keys {
		c.UI.Error("Error! Missing KEY argument")
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	opts := &api.QueryOptions{AllowStale: c.http.Stale()}
	switch {
	case c.keys && c.recurse:
		return c.listPairs(client.KV(), key, opts, true)
	case c.keys:
		return c.listKeys(client.KV(), key, opts)
	case c.recurse:
		return c.listPairs(client.KV(), key, opts, false)
	default:
		return c.getPair(client.KV(), key, opts)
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

// listKeys shows the keys that start with the prefix, up to the separator.
func (c *cmd) listKeys(kv *api.KV, prefix string, opts *api.QueryOptions) int {
	keys, _, err := kv.Keys(prefix, c.separator, opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	for _, k := range keys {
		c.UI.Info(k)
	}
	return 0
}

// listPairs shows each pair that starts with the prefix. If keysOnly is
// true, it shows the keys and not the values.
func (c *cmd) listPairs(kv *api.KV, prefix string, opts *api.QueryOptions, keysOnly bool) int {
	pairs, _, err := kv.List(prefix, opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	for i, pair := range pairs {
		if !c.detailed {
			c.UI.Info(c.pairLine(pair, keysOnly))
			continue
		}
		if !c.showDetailed(pair, keysOnly) {
			return 1
		}
		if i < len(pairs)-1 {
			c.UI.Info("")
		}
	}
	return 0
}

// getPair shows the value of one key.
func (c *cmd) getPair(kv *api.KV, key string, opts *api.QueryOptions) int {
	pair, _, err := kv.Get(key, opts)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	if pair == nil {
		c.UI.Error(fmt.Sprintf("Error! No key exists at: %s", key))
		return 1
	}

	if c.detailed {
		if !c.showDetailed(pair, false) {
			return 1
		}
		return 0
	}

	if c.base64encode {
		c.UI.Info(base64.StdEncoding.EncodeToString(pair.Value))
	} else {
		c.UI.Info(string(pair.Value))
	}
	return 0
}

// pairLine returns the line for one pair in a list that is not detailed.
func (c *cmd) pairLine(pair *api.KVPair, keysOnly bool) string {
	switch {
	case keysOnly:
		return pair.Key
	case c.base64encode:
		return pair.Key + ":" + base64.StdEncoding.EncodeToString(pair.Value)
	default:
		return pair.Key + ":" + string(pair.Value)
	}
}

// showDetailed shows the metadata of one pair. If it cannot format the
// pair, it shows an error and returns false.
func (c *cmd) showDetailed(pair *api.KVPair, keysOnly bool) bool {
	var b bytes.Buffer
	if err := prettyKVPair(&b, pair, c.base64encode, keysOnly); err != nil {
		noun := "pair"
		if keysOnly {
			noun = "key"
		}
		c.UI.Error(fmt.Sprintf("Error rendering KV %s: %s", noun, err))
		return false
	}

	c.UI.Info(b.String())
	return true
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

// prettyKVPair writes the metadata of the pair as a table to w. If keysOnly
// is true, it does not write the value.
func prettyKVPair(w io.Writer, pair *api.KVPair, base64EncodeValue, keysOnly bool) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "CreateIndex\t%d\n", pair.CreateIndex)
	fmt.Fprintf(&b, "Flags\t%d\n", pair.Flags)
	fmt.Fprintf(&b, "Key\t%s\n", pair.Key)
	fmt.Fprintf(&b, "LockIndex\t%d\n", pair.LockIndex)
	fmt.Fprintf(&b, "ModifyIndex\t%d\n", pair.ModifyIndex)
	if pair.Session == "" {
		b.WriteString("Session\t-\n")
	} else {
		fmt.Fprintf(&b, "Session\t%s\n", pair.Session)
	}
	if pair.Partition != "" {
		fmt.Fprintf(&b, "Partition\t%s\n", pair.Partition)
	}
	if pair.Namespace != "" {
		fmt.Fprintf(&b, "Namespace\t%s\n", pair.Namespace)
	}
	switch {
	case keysOnly:
	case base64EncodeValue:
		fmt.Fprintf(&b, "Value\t%s", base64.StdEncoding.EncodeToString(pair.Value))
	default:
		fmt.Fprintf(&b, "Value\t%s", pair.Value)
	}

	tw := tabwriter.NewWriter(w, 0, 2, 6, ' ', 0)
	if _, err := tw.Write(b.Bytes()); err != nil {
		return err
	}
	return tw.Flush()
}

const (
	synopsis = "Retrieves or lists data from the KV store"
	help     = `
Usage: miso kv get [options] [KEY_OR_PREFIX]

  Retrieves the value from OpenMiso's key-value store at the given key name. If no
  key exists with that name, an error is returned. If a key exists with that
  name but has no data, nothing is returned. If the name or prefix is omitted,
  it defaults to "" which is the root of the key-value store.

  To retrieve the value for the key named "foo" in the key-value store:

      $ miso kv get foo

  This will return the original, raw value stored in OpenMiso. To view detailed
  information about the key, specify the "-detailed" flag. This will output all
  known metadata about the key including ModifyIndex and any user-supplied
  flags:

      $ miso kv get -detailed foo

  To treat the path as a prefix and list all keys which start with the given
  prefix, specify the "-recurse" flag:

      $ miso kv get -recurse foo

  This will return all key-value pairs. To just list the keys which start with
  the specified prefix, use the "-keys" option instead:

      $ miso kv get -keys foo

  For a full list of options and examples, please see the OpenMiso documentation.
`
)
