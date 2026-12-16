// SPDX-License-Identifier: MPL-2.0

// Package agent contains the "miso snapshot agent" command. It takes snapshots
// of the servers on a schedule and stores them in a directory (ADR-0028).
package agent

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/logging"
)

// catalogTimeout is the maximum time of a request to the local agent for the
// service and its checks.
const catalogTimeout = 10 * time.Second

// New returns the "miso snapshot agent" command. It stops when shutdownCh
// receives a value or closes.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	c := &cmd{UI: ui, shutdownCh: shutdownCh}
	c.init()
	return c
}

// cmd is the "miso snapshot agent" command.
type cmd struct {
	UI         cli.Ui
	shutdownCh <-chan struct{}
	flags      *flag.FlagSet
	http       *flags.HTTPFlags
	help       string

	configPaths []string
	logLevel    string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.Var((*flags.AppendSliceValue)(&c.configPaths), "config",
		"A .cue or .json file, or a directory with these files. You can give it more than one time.")
	c.flags.StringVar(&c.logLevel, "log-level", "info",
		"The log level: trace, debug, info, warn or error.")
	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run takes snapshots until the command stops. It returns the exit code.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if err := c.run(); err != nil {
		c.UI.Error(fmt.Sprintf("Error: %s", err))
		return 1
	}
	return 0
}

func (c *cmd) run() error {
	if c.flags.NArg() > 0 {
		return fmt.Errorf("too many arguments (expected 0, got %d)", c.flags.NArg())
	}
	cfg, err := loadSettings(c.configPaths)
	if err != nil {
		return err
	}
	if cfg.Snapshot.Interval > 0 && c.http.Datacenter() != "" {
		// The lock and the service are in the local datacenter.
		return errors.New("-datacenter needs snapshot_agent.snapshot.interval 0")
	}
	logger, err := logging.Setup(&logging.Config{
		LogLevel: c.logLevel, Name: "snapshot_agent",
		EnableSyslog: cfg.Log.EnableSyslog, SyslogFacility: cfg.Log.SyslogFacility,
	}, &cli.UiWriter{Ui: c.UI})
	if err != nil {
		return err
	}
	r, err := c.newRunner(&cfg, slog.New(logger.Handler()))
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		select {
		case <-c.shutdownCh:
		case <-ctx.Done():
		}
	}()
	if cfg.Snapshot.Interval == 0 {
		_, err := r.snapshot(ctx)
		return err
	}
	r.logger.Info("Snapshot agent running", "interval", cfg.Snapshot.Interval, "retain", cfg.Snapshot.Retain)
	r.run(ctx)
	r.logger.Info("Snapshot agent stopped")
	return nil
}

func (c *cmd) newRunner(cfg *settings, logger *slog.Logger) (*runner, error) {
	store, err := openLocalStore(cfg.BackupDestinations.LocalStorage[0].Path)
	if err != nil {
		return nil, err
	}
	client, err := c.http.APIClient()
	if err != nil {
		return nil, fmt.Errorf("make the API client: %w", err)
	}
	service, err := c.newService(cfg, logger)
	if err != nil {
		return nil, err
	}
	return &runner{
		client: client, logger: logger, store: store, service: service,
		cfg: cfg.Snapshot, stale: c.http.Stale(),
	}, nil
}

// newService uses a client with a timeout, so that a request that does not end
// cannot stop the updates of the checks.
func (c *cmd) newService(cfg *settings, logger *slog.Logger) (*catalogService, error) {
	config := api.DefaultConfig()
	c.http.MergeOntoConfig(config)
	httpClient, err := api.NewHttpClient(config.Transport, config.TLSConfig)
	if err != nil {
		return nil, fmt.Errorf("make the HTTP client: %w", err)
	}
	httpClient.Timeout = catalogTimeout
	config.HttpClient = httpClient
	client, err := api.NewClient(config)
	if err != nil {
		return nil, fmt.Errorf("make the API client: %w", err)
	}
	return newCatalogService(client, logger, cfg.Snapshot)
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Takes snapshots of OpenMiso server state on a schedule"

const help = `
Usage: miso snapshot agent -config PATH [options]

  Takes a snapshot of the state of the OpenMiso servers on a schedule, verifies
  it and stores it in a directory. A snapshot contains secrets, so protect the
  directory.

  You can run more than one snapshot agent. They use a lock in the KV store, and
  only the holder of the lock takes snapshots. Each agent is a service in the
  catalog, with health checks.

  This configuration shows the defaults. Only the path has no default:

    snapshot_agent: {
      snapshot: {
        interval:         "1h"
        retain:           30
        service:          "miso-snapshot"
        deregister_after: "72h"
        lock_key:         "miso-snapshot/lock"
        max_failures:     3
      }
      backup_destinations: local_storage: [{path: "/var/backups/miso"}]
      log: {enable_syslog: false, syslog_facility: "LOCAL0"}
    }

  With the interval "0", the command takes one snapshot and stops. It does not
  use the lock and the catalog.

  If ACLs are enabled, the token needs acl = "write". It also needs "write" for
  the lock key, the service and the session of the node.
`
