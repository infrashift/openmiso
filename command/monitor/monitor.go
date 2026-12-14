// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package monitor contains the "miso monitor" command. It streams the logs of the agent.
package monitor

import (
	"flag"
	"fmt"
	"sync"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

// cmd is the "miso monitor" command. It streams the logs of an agent.
type cmd struct {
	UI    cli.Ui
	help  string
	flags *flag.FlagSet
	http  *flags.HTTPFlags

	shutdownCh <-chan struct{}

	lock     sync.Mutex
	quitting bool

	// flags
	logLevel string
	logJSON  bool
}

// New returns the "miso monitor" command.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	c := &cmd{UI: ui, shutdownCh: shutdownCh}
	c.init()
	return c
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.StringVar(&c.logLevel, "log-level", "INFO",
		"Log level of the agent.")
	c.flags.BoolVar(&c.logJSON, "log-json", false,
		"Output logs in JSON format.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run streams the logs of the agent until the agent ends the stream or the
// command gets a stop signal. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	eventDoneCh := make(chan struct{})
	logCh, ok := c.startMonitor(client, eventDoneCh)
	if !ok {
		return 1
	}

	go c.writeLogs(logCh, eventDoneCh)

	select {
	case <-eventDoneCh:
		return 1
	case <-c.shutdownCh:
		c.lock.Lock()
		c.quitting = true
		c.lock.Unlock()
	}

	return 0
}

// startMonitor starts the log stream in the format of the -log-json flag. If
// the start fails, it shows an error and returns false.
func (c *cmd) startMonitor(client *api.Client, stopCh chan struct{}) (<-chan string, bool) {
	if c.logJSON {
		logCh, err := client.Agent().MonitorJSON(c.logLevel, stopCh, nil)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Error starting JSON monitor: %s", err))
			return nil, false
		}
		return logCh, true
	}

	logCh, err := client.Agent().Monitor(c.logLevel, stopCh, nil)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error starting monitor: %s", err))
		return nil, false
	}
	return logCh, true
}

// writeLogs writes each log line until the stream ends. An empty line or a
// closed channel ends the stream. Then writeLogs closes doneCh.
func (c *cmd) writeLogs(logCh <-chan string, doneCh chan struct{}) {
	defer close(doneCh)
	for log := range logCh {
		if log == "" {
			break
		}
		c.UI.Info(log)
	}

	c.lock.Lock()
	defer c.lock.Unlock()
	if !c.quitting {
		c.UI.Info("")
		c.UI.Output("Remote side ended the monitor! This usually means that the\n" +
			"remote side has exited or crashed.")
	}
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Stream logs from an OpenMiso agent"

const help = `
Usage: miso monitor [options]

  Shows recent log messages of an OpenMiso agent, and attaches to the agent,
  outputting log messages as they occur in real time. The monitor lets you
  listen for log levels that may be filtered out of the OpenMiso agent. For
  example your agent may only be logging at INFO level, but with the monitor
  you can see the DEBUG level logs.
`
