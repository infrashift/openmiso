// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package watch contains the "miso watch" command. It watches a view of the data and runs a handler when the view changes.
package watch

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	osexec "os/exec"
	"strconv"
	"strings"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/exec"
	"github.com/infrashift/openmiso/api"
	consulwatch "github.com/infrashift/openmiso/api/watch"
	"github.com/infrashift/openmiso/command/flags"
)

// New returns the "miso watch" command.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	c := &cmd{UI: ui, shutdownCh: shutdownCh}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	shutdownCh <-chan struct{}

	// flags
	watchType   string
	key         string
	prefix      string
	service     string
	tag         []string
	passingOnly string
	state       string
	name        string
	shell       bool
	filter      string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.watchType, "type", "",
		"Specifies the watch type. One of key, keyprefix, services, nodes, "+
			"service, checks, or event.")
	c.flags.StringVar(&c.key, "key", "",
		"Specifies the key to watch. Only for 'key' type.")
	c.flags.StringVar(&c.prefix, "prefix", "",
		"Specifies the key prefix to watch. Only for 'keyprefix' type.")
	c.flags.StringVar(&c.service, "service", "",
		"Specifies the service to watch. Required for 'service' type, "+
			"optional for 'checks' type.")
	c.flags.Var((*flags.AppendSliceValue)(&c.tag), "tag", "Specifies the service tag(s) to filter on. "+
		"Optional for 'service' type. May be specified multiple times")
	c.flags.StringVar(&c.passingOnly, "passingonly", "",
		"Specifies if only hosts passing all checks are displayed. "+
			"Optional for 'service' type, must be one of `[true|false]`. Defaults false.")
	c.flags.BoolVar(&c.shell, "shell", true,
		"Use a shell to run the command (can set a custom shell via the SHELL "+
			"environment variable).")
	c.flags.StringVar(&c.state, "state", "",
		"Specifies the states to watch. Optional for 'checks' type.")
	c.flags.StringVar(&c.name, "name", "",
		"Specifies an event name to watch. Only for 'event' type.")
	c.flags.StringVar(&c.filter, "filter", "", "Filter to use with the request")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

func (c *cmd) loadToken() (string, error) {
	httpCfg := api.DefaultConfig()
	c.http.MergeOntoConfig(httpCfg)
	// Trigger the Client init to do any last-minute updates to the Config.
	if _, err := api.NewClient(httpCfg); err != nil {
		return "", err
	}

	return httpCfg.Token, nil
}

// Run watches the view and runs the handler at each change. It returns the
// exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// The command needs a type.
	if c.watchType == "" {
		c.UI.Error("Watch type must be specified")
		c.UI.Error("")
		c.UI.Error(c.Help())
		return 1
	}

	token, err := c.loadToken()
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	params, ok := c.watchParams(token)
	if !ok {
		return 1
	}

	// Make the watch.
	wp, err := consulwatch.Parse(params)
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	if strings.HasPrefix(wp.Type, "connect_") || strings.HasPrefix(wp.Type, "agent_") {
		c.UI.Error(fmt.Sprintf("Type %s is not supported in the CLI tool", wp.Type))
		return 1
	}

	if !c.pingAgent() {
		return 1
	}

	// errExit is the exit code of the handler: 0 or 1.
	errExit := 0
	wp.Handler = c.handler(wp, &errExit)

	// Stop at a shutdown signal.
	go func() {
		<-c.shutdownCh
		wp.Stop()
		os.Exit(0)
	}()

	// Run the watch.
	if err := wp.Run(c.http.Addr()); err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	return errExit
}

// pingAgent makes sure that the API answers before the loop of the watch
// starts. The API has no /ping endpoint. So pingAgent uses the
// /status/leader endpoint. It needs no ACL token, and it always answers the
// client if the network operates correctly. If an error occurs, it shows the
// error and returns false.
func (c *cmd) pingAgent() bool {
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return false
	}
	if _, err = client.Status().Leader(); err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return false
	}
	return true
}

// handler returns the handler of the watch. Without arguments, the handler
// writes the data one time and stops the watch. With arguments, it runs them
// as a command at each change. If the handler fails, it stops the watch and
// sets errExit to 1.
func (c *cmd) handler(wp *consulwatch.Plan, errExit *int) consulwatch.HandlerFunc {
	if len(c.flags.Args()) == 0 {
		return func(_ uint64, data interface{}) {
			defer wp.Stop()
			if !c.writeData(data) {
				*errExit = 1
			}
		}
	}
	return func(idx uint64, data interface{}) {
		if !c.runHandler(idx, data) {
			wp.Stop()
			*errExit = 1
		}
	}
}

// watchParams returns the parameters of the watch from the flags. If a flag
// is not correct, it shows an error and returns false.
func (c *cmd) watchParams(token string) (map[string]interface{}, bool) {
	params := map[string]interface{}{"type": c.watchType}
	strParams := []struct{ key, value string }{
		{"datacenter", c.http.Datacenter()},
		{"token", token},
		{"key", c.key},
		{"prefix", c.prefix},
		{"service", c.service},
		{"filter", c.filter},
		{"state", c.state},
		{"name", c.name},
	}
	for _, p := range strParams {
		if p.value != "" {
			params[p.key] = p.value
		}
	}
	if len(c.tag) > 0 {
		params["tag"] = c.tag
	}
	if c.http.Stale() {
		params["stale"] = true
	}
	if c.passingOnly != "" {
		b, err := strconv.ParseBool(c.passingOnly)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Failed to parse passingonly flag: %s", err))
			return nil, false
		}
		params["passingonly"] = b
	}
	return params, true
}

// writeData writes the data of the watch as indented JSON. If the encoding
// fails, it shows an error and returns false.
func (c *cmd) writeData(data interface{}) bool {
	buf, err := json.MarshalIndent(data, "", "    ")
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error encoding output: %s", err))
		return false
	}
	c.UI.Output(string(buf))
	return true
}

// runHandler runs the handler command with the data of the watch as JSON on
// its stdin. If the handler fails, it shows an error and returns false.
func (c *cmd) runHandler(idx uint64, data interface{}) bool {
	doneCh := make(chan struct{})
	defer close(doneCh)
	logFn := func(err error) {
		c.UI.Error(fmt.Sprintf("Warning, could not forward signal: %s", err))
	}

	// Make the command.
	var cmd *osexec.Cmd
	var err error
	if c.shell {
		cmd, err = exec.Script(strings.Join(c.flags.Args(), " "))
	} else {
		cmd, err = exec.Subprocess(c.flags.Args())
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error executing handler: %s", err))
		return false
	}
	cmd.Env = append(os.Environ(),
		"MISO_INDEX="+strconv.FormatUint(idx, 10),
	)

	// Encode the input.
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(data); err != nil {
		c.UI.Error(fmt.Sprintf("Error encoding output: %s", err))
		return false
	}
	cmd.Stdin = &buf
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Start the handler.
	if err := cmd.Start(); err != nil {
		c.UI.Error(fmt.Sprintf("Error starting handler: %s", err))
		return false
	}

	// Forward the signals to the handler.
	agent.ForwardSignals(cmd, logFn, doneCh)

	// Wait until the handler stops.
	if err := cmd.Wait(); err != nil {
		c.UI.Error(fmt.Sprintf("Error executing handler: %s", err))
		return false
	}
	return true
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Watch for changes in OpenMiso"

const help = `
Usage: miso watch [options] [child...]

  Watches for changes in a given data view from OpenMiso. If a child process
  is specified, it will be invoked with the latest results on changes. Otherwise,
  the latest values are dumped to stdout and the watch terminates.

  Providing the watch type is required, and other parameters may be required
  or supported depending on the watch type.
`
