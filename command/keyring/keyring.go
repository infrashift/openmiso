// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package keyring contains the "miso keyring" command. It manages the gossip encryption keys.
package keyring

import (
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent"
	consulapi "github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso keyring" command.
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
	installKey      string
	useKey          string
	removeKey       string
	listKeys        bool
	listPrimaryKeys bool
	relay           int
	local           bool
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.installKey, "install", "",
		"Install a new encryption key. This will broadcast the new key to "+
			"all members in the cluster.")
	c.flags.StringVar(&c.useKey, "use", "",
		"Change the primary encryption key, which is used to encrypt "+
			"messages. The key must already be installed before this operation "+
			"can succeed.")
	c.flags.StringVar(&c.removeKey, "remove", "",
		"Remove the given key from the cluster. This operation may only be "+
			"performed on keys which are not currently the primary key.")
	c.flags.BoolVar(&c.listKeys, "list", false,
		"List all keys currently in use within the cluster.")
	c.flags.BoolVar(&c.listPrimaryKeys, "list-primary", false,
		"List all primary keys currently in use within the cluster.")
	c.flags.IntVar(&c.relay, "relay-factor", 0,
		"Setting this to a non-zero value will cause nodes to relay their response "+
			"to the operation through this many randomly-chosen other nodes in the "+
			"cluster. The maximum allowed value is 5.")
	c.flags.BoolVar(&c.local, "local-only", false,
		"Setting this to true will force the keyring query to only hit local servers "+
			"(no WAN traffic). This flag can only be set for list queries.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

func numberActions(listKeys, listPrimaryKeys bool, installKey, useKey, removeKey string) int {
	count := 0
	if listKeys {
		count++
	}
	if listPrimaryKeys {
		count++
	}
	for _, arg := range []string{installKey, useKey, removeKey} {
		if arg != "" {
			count++
		}
	}
	return count
}

func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	c.UI = &cli.PrefixedUi{
		OutputPrefix: "",
		InfoPrefix:   "==> ",
		ErrorPrefix:  "",
		Ui:           c.UI,
	}

	num := numberActions(c.listKeys, c.listPrimaryKeys, c.installKey, c.useKey, c.removeKey)
	if num == 0 {
		c.UI.Error(c.Help())
		return 1
	}
	if num > 1 {
		c.UI.Error("Only a single action is allowed")
		return 1
	}

	// Verify the relay factor.
	relayFactor, err := agent.ParseRelayFactor(c.relay)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error parsing relay factor: %s", err))
		return 1
	}

	// Verify the -local-only flag.
	err = agent.ValidateLocalOnly(c.local, c.listKeys)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error validating local-only: %s", err))
		return 1
	}

	// All other operations need a client connection.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	if c.listKeys || c.listPrimaryKeys {
		return c.list(client, relayFactor)
	}
	return c.change(client, &consulapi.WriteOptions{RelayFactor: relayFactor})
}

// list writes the installed keys, or with -list-primary only the primary
// keys. It returns the exit code.
func (c *cmd) list(client *consulapi.Client, relayFactor uint8) int {
	msg := "Gathering installed encryption keys..."
	if c.listPrimaryKeys {
		msg = "Gathering installed primary encryption keys..."
	}
	c.UI.Info(msg)
	responses, err := client.Operator().KeyringList(&consulapi.QueryOptions{RelayFactor: relayFactor, LocalOnly: c.local})
	if err != nil {
		c.UI.Error(fmt.Sprintf("error: %s", err))
		return 1
	}
	for _, response := range responses {
		keys := response.Keys
		if c.listPrimaryKeys {
			keys = response.PrimaryKeys
		}
		c.UI.Output(formatResponse(response, keys))
	}
	return 0
}

// change installs, uses or removes a key, as the flags tell. It returns the
// exit code.
func (c *cmd) change(client *consulapi.Client, opts *consulapi.WriteOptions) int {
	operator := client.Operator()
	var msg string
	var err error
	switch {
	case c.installKey != "":
		msg = "Installing new gossip encryption key..."
		c.UI.Info(msg)
		err = operator.KeyringInstall(c.installKey, opts)
	case c.useKey != "":
		msg = "Changing primary gossip encryption key..."
		c.UI.Info(msg)
		err = operator.KeyringUse(c.useKey, opts)
	case c.removeKey != "":
		msg = "Removing gossip encryption key..."
		c.UI.Info(msg)
		err = operator.KeyringRemove(c.removeKey, opts)
	default:
		// Run counts the actions, so this case does not occur.
		return 0
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("error: %s", err))
		return 1
	}
	return 0
}

func formatResponse(response *consulapi.KeyringResponse, keys map[string]int) string {
	b := new(strings.Builder)
	b.WriteString("\n")
	b.WriteString(poolName(response.Datacenter, response.WAN, response.Partition, response.Segment))
	b.WriteString(formatMessages(response.Messages))
	b.WriteString(formatKeys(keys, response.NumNodes))
	return strings.TrimRight(b.String(), "\n")
}

func poolName(dc string, wan bool, partition, segment string) string {
	pool := fmt.Sprintf("%s (LAN)", dc)
	if wan {
		pool = "WAN"
	}

	var suffix string
	if segment != "" {
		suffix = fmt.Sprintf(" [%s]", segment)
	} else if !acl.IsDefaultPartition(partition) {
		suffix = fmt.Sprintf(" [partition: %s]", partition)
	}
	return fmt.Sprintf("%s%s:\n", pool, suffix)
}

func formatMessages(messages map[string]string) string {
	b := new(strings.Builder)
	// Sort the senders. A map has no order, so else the output changes from
	// one run to the next.
	for _, from := range slices.Sorted(maps.Keys(messages)) {
		fmt.Fprintf(b, "  ===> %s: %s\n", from, messages[from])
	}
	return b.String()
}

func formatKeys(keys map[string]int, total int) string {
	b := new(strings.Builder)
	// Sort the keys, for the same reason as in formatMessages.
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		fmt.Fprintf(b, "  %s [%d/%d]\n", key, keys[key], total)
	}
	return b.String()
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Manages gossip layer encryption keys"
	help     = `
Usage: miso keyring [options]

  Manages encryption keys used for gossip messages. Gossip encryption is
  optional. When enabled, this command may be used to examine active encryption
  keys in the cluster, add new keys, and remove old ones. When combined, this
  functionality provides the ability to perform key rotation cluster-wide,
  without disrupting the cluster.

  All operations performed by this command can only be run against server nodes,
  and affect both the LAN and WAN keyrings in lock-step.

  All variations of the keyring command return 0 if all nodes reply and there
  are no errors. If any node fails to reply or reports failure, the exit code
  will be 1.
`
)
