// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package agent holds the "miso agent" command. The command starts the
// OpenMiso agent and runs it until a signal stops it.
package agent

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	mcli "github.com/hashicorp/cli"
	"github.com/hashicorp/go-hclog"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/command/cli"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/logging"
	consulversion "github.com/infrashift/openmiso/version"
)

// New returns the "miso agent" command. It returns nil when the build date
// is not valid.
func New(ui cli.UI) *cmd {
	buildDate, err := time.Parse(time.RFC3339, consulversion.BuildDate)
	if err != nil {
		ui.Error(fmt.Sprintf("Fatal error with internal time set; check makefile for build date %v %v \n", buildDate, err))
		return nil
	}

	c := &cmd{
		ui:                ui,
		revision:          consulversion.GitCommit,
		version:           consulversion.Version,
		versionPrerelease: consulversion.VersionPrerelease,
		versionHuman:      consulversion.GetHumanVersion(),
		buildDate:         buildDate,
		flags:             flag.NewFlagSet("", flag.ContinueOnError),
	}
	config.AddFlags(c.flags, &c.configLoadOpts)
	c.flags.BoolVar(&c.validateOnly, "validate-only", false,
		"Unify the configuration, print it as CUE and stop. The agent does not start.")
	c.flags.BoolVar(&c.printVersion, "version", false, "Print the version and stop.")
	c.help = flags.Usage(help, c.flags)
	return c
}

// cmd is the "miso agent" command. It runs an OpenMiso agent. The command
// ends when the agent stops or when a signal stops it. A second stop signal
// during the graceful leave stops the command at once.
type cmd struct {
	ui                cli.UI
	flags             *flag.FlagSet
	help              string
	revision          string
	version           string
	versionPrerelease string
	versionHuman      string
	buildDate         time.Time
	configLoadOpts    config.LoadOpts
	validateOnly      bool
	printVersion      bool
	logger            hclog.InterceptLogger
}

// gracefulTimeout is the maximum time of the graceful leave.
const gracefulTimeout = 15 * time.Second

func (c *cmd) Run(args []string) int {
	code := c.run(args)
	if c.logger != nil {
		c.logger.Info("Exit code", "code", code)
	}
	return code
}

func (c *cmd) run(args []string) int {
	ui := &mcli.PrefixedUi{
		OutputPrefix: "==> ",
		InfoPrefix:   "    ", // Note that startupLogger also uses this prefix
		ErrorPrefix:  "==> ",
		Ui:           c.ui,
	}

	if code, done := c.parseArgs(ui, args); done {
		return code
	}
	return c.start(ui)
}

// parseArgs parses the flags and does the actions of the `-version` and
// `-validate-only` flags. It returns done as true when the command must stop with the code.
func (c *cmd) parseArgs(ui mcli.Ui, args []string) (code int, done bool) {
	if err := c.flags.Parse(args); err != nil {
		if !strings.Contains(err.Error(), "help requested") {
			ui.Error(fmt.Sprintf("error parsing flags: %v", err))
		}
		return 1, true
	}
	if len(c.flags.Args()) > 0 {
		ui.Error(fmt.Sprintf("Unexpected extra arguments: %v", c.flags.Args()))
		return 1, true
	}
	if c.printVersion {
		c.ui.Output(c.versionHuman)
		return 0, true
	}
	if c.validateOnly {
		return c.printUnified(), true
	}
	return 0, false
}

// start makes the agent, shows the configuration and starts the agent. Then
// it runs the agent until it stops. It returns the exit code.
func (c *cmd) start(ui *mcli.PrefixedUi) int {
	// FIXME: The logs must go to stderr. Older releases sent them to stdout,
	// so stdout stays in use for now. A future release must change this.
	logGate := &logging.GatedWriter{Writer: c.ui.Stdout()}

	// Catch the signals that come before the agent starts.
	signalCh := make(chan os.Signal, 10)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)

	ctx, cancel := context.WithCancel(context.Background())

	// The startup logger writes the log lines before the real logger is
	// ready. After that, it sends them to the real logger.
	suLogger := newStartupLogger()
	go handleStartupSignals(ctx, cancel, signalCh, suLogger)

	a, rc, err := c.newAgent(logGate)
	if err != nil {
		ui.Error(err.Error())
		return 1
	}

	// Use the real logger in the startup logger from now on.
	suLogger.SetLogger(c.logger)

	if rc.Logging.LogJSON {
		// With JSON logs, show only the error output.
		ui.Ui = &cli.BasicUI{
			BasicUi: mcli.BasicUi{ErrorWriter: c.ui.Stderr(), Writer: io.Discard},
		}
	}
	c.showConfig(ui, rc)
	logGate.Flush()

	err = a.Start(ctx)
	signal.Stop(signalCh)
	cancel()

	if err != nil {
		c.logger.Error("Error starting agent", "error", err)
		return 1
	}
	return c.serve(a, rc)
}

// newAgent loads the configuration and makes the agent. It also sets the
// logger of the command.
func (c *cmd) newAgent(logGate io.Writer) (*agent.Agent, *config.RuntimeConfig, error) {
	loader := func(source config.Source) (config.LoadResult, error) {
		c.configLoadOpts.DefaultConfig = source
		return config.Load(c.configLoadOpts)
	}
	bd, err := agent.NewBaseDeps(loader, logGate, nil)
	if err != nil {
		return nil, nil, err
	}
	c.logger = bd.Logger
	a, err := agent.New(bd)
	if err != nil {
		return nil, nil, err
	}
	return a, bd.RuntimeConfig, nil
}

// showConfig shows the main values of the agent configuration.
func (c *cmd) showConfig(ui mcli.Ui, rc *config.RuntimeConfig) {
	ui.Output("Starting OpenMiso agent...")

	segment := rc.SegmentName
	if rc.ServerMode {
		segment = "<all>"
	}
	ui.Info(fmt.Sprintf("           Version: '%s'", c.versionHuman))
	if strings.Contains(c.versionHuman, "dev") {
		ui.Info(fmt.Sprintf("          Revision: '%s'", c.revision))
	}
	ui.Info(fmt.Sprintf("        Build Date: '%s'", c.buildDate))
	ui.Info(fmt.Sprintf("           Node ID: '%s'", rc.NodeID))
	ui.Info(fmt.Sprintf("         Node name: '%s'", rc.NodeName))
	if ap := rc.PartitionOrEmpty(); ap != "" {
		ui.Info(fmt.Sprintf("         Partition: '%s'", ap))
	}
	ui.Info(fmt.Sprintf("        Datacenter: '%s' (Segment: '%s')", rc.Datacenter, segment))
	ui.Info(fmt.Sprintf("            Server: %v (Bootstrap: %v)", rc.ServerMode, rc.Bootstrap))
	ui.Info(fmt.Sprintf("       Client Addr: %v (HTTP: %d, HTTPS: %d, gRPC: %d, gRPC-TLS: %d, DNS: %d)", rc.ClientAddrs,
		rc.HTTPPort, rc.HTTPSPort, rc.GRPCPort, rc.GRPCTLSPort, rc.DNSPort))
	ui.Info(fmt.Sprintf("      Cluster Addr: %v (LAN: %d, WAN: %d)", rc.AdvertiseAddrLAN,
		rc.SerfPortLAN, rc.SerfPortWAN))
	ui.Info(fmt.Sprintf(" Gossip Encryption: %t", rc.EncryptKey != ""))
	ui.Info(fmt.Sprintf("  Auto-Encrypt-TLS: %t", rc.AutoEncryptTLS || rc.AutoEncryptAllowTLS))
	ui.Info(fmt.Sprintf("       ACL Enabled: %t", rc.ACLsEnabled))
	if rc.ServerMode {
		ui.Info(fmt.Sprintf(" Reporting Enabled: %t", rc.Reporting.License.Enabled))
	}
	ui.Info(fmt.Sprintf("ACL Default Policy: %s", rc.ACLResolverSettings.ACLDefaultPolicy))
	ui.Info(fmt.Sprintf("         HTTPS TLS: Verify Incoming: %t, Verify Outgoing: %t, Min Version: %s",
		rc.TLS.HTTPS.VerifyIncoming, rc.TLS.HTTPS.VerifyOutgoing, rc.TLS.HTTPS.TLSMinVersion))
	ui.Info(fmt.Sprintf("          gRPC TLS: Verify Incoming: %t, Min Version: %s", rc.TLS.GRPC.VerifyIncoming, rc.TLS.GRPC.TLSMinVersion))
	ui.Info(fmt.Sprintf("  Internal RPC TLS: Verify Incoming: %t, Verify Outgoing: %t (Verify Hostname: %t), Min Version: %s",
		rc.TLS.InternalRPC.VerifyIncoming, rc.TLS.InternalRPC.VerifyOutgoing, rc.TLS.InternalRPC.VerifyServerHostname, rc.TLS.InternalRPC.TLSMinVersion))
	// Start the log stream.
	ui.Output("")
	ui.Output("Log data will now stream in as it occurs:\n")
}

// serve runs the started agent until it stops or until a signal stops it.
// It returns the exit code.
func (c *cmd) serve(a *agent.Agent, rc *config.RuntimeConfig) int {
	// Stop the agent before the endpoints.
	defer a.ShutdownEndpoints()
	defer c.shutdownAgent(a)

	// Tell the agent that the registration is complete.
	a.StartSync()

	c.logger.Info("OpenMiso agent running!")

	signalCh := make(chan os.Signal, 10)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)

	// semscope: allow(NASA-P10-02) the loop runs until the agent stops or a signal stops it.
	for {
		sig, code, done := c.nextSignal(a, signalCh)
		if done {
			return code
		}

		switch sig {
		case syscall.SIGPIPE:
			// Ignore SIGPIPE.
		case syscall.SIGHUP:
			c.logger.Info("Caught", "signal", sig)
			if err := a.ReloadConfig(); err != nil {
				c.logger.Error("Reload config failed", "error", err)
			}
			rc = a.GetConfig()
		default:
			c.logger.Info("Caught", "signal", sig)
			return c.leave(a, rc, sig, signalCh)
		}
	}
}

// nextSignal waits for a signal or for the agent to stop. When the agent
// stops, it returns done as true and the exit code.
func (c *cmd) nextSignal(a *agent.Agent, signalCh <-chan os.Signal) (sig os.Signal, code int, done bool) {
	select {
	case s := <-signalCh:
		return s, 0, false
	case err := <-a.RetryJoinCh():
		c.logger.Error("Retry join failed", "error", err)
		return nil, 1, true
	case <-a.Failed():
		// The deferred shutdown logs the applicable error.
		return nil, 1, true
	case <-a.ShutdownCh():
		// The agent is already down.
		return nil, 0, true
	}
}

// leave stops the agent after the stop signal sig. When the configuration
// allows it, the agent leaves the cluster first. It returns the exit code.
func (c *cmd) leave(a *agent.Agent, rc *config.RuntimeConfig, sig os.Signal, signalCh <-chan os.Signal) int {
	graceful := (sig == os.Interrupt && !rc.SkipLeaveOnInt) || (sig == syscall.SIGTERM && rc.LeaveOnTerm)
	if !graceful {
		c.logger.Info("Graceful shutdown disabled. Exiting")
		return 1
	}

	c.logger.Info("Gracefully shutting down agent...")
	gracefulCh := make(chan struct{})
	go func() {
		if err := a.Leave(); err != nil {
			c.logger.Error("Error on leave", "error", err)
			return
		}
		close(gracefulCh)
	}()

	return c.waitLeave(signalCh, gracefulCh, gracefulTimeout)
}

// waitLeave waits until the graceful leave completes, a second signal comes
// or the timeout ends. It returns the exit code.
func (c *cmd) waitLeave(signalCh <-chan os.Signal, gracefulCh <-chan struct{}, timeout time.Duration) int {
	select {
	case sig := <-signalCh:
		c.logger.Info("Caught second signal, Exiting", "signal", sig)
		return 1
	case <-time.After(timeout):
		c.logger.Info("Timeout on graceful leave. Exiting")
		return 1
	case <-gracefulCh:
		c.logger.Info("Graceful exit completed")
		return 0
	}
}

// shutdownAgent stops the agent. It logs the error of the stop.
func (c *cmd) shutdownAgent(a *agent.Agent) {
	if err := a.ShutdownAgent(); err != nil {
		c.logger.Error("Error on shutdown", "error", err)
	}
}

// handleStartupSignals logs the signals that come before the agent starts.
// It ignores SIGPIPE. A stop signal cancels the start.
func handleStartupSignals(ctx context.Context, cancel context.CancelFunc, signalCh chan os.Signal, logger *startupLogger) {
	// semscope: allow(NASA-P10-02) the loop runs until ctx ends or a stop signal comes.
	for {
		var sig os.Signal
		select {
		case s := <-signalCh:
			sig = s
		case <-ctx.Done():
			return
		}

		switch sig {
		case syscall.SIGPIPE:
			continue

		case syscall.SIGHUP:
			err := errors.New("cannot reload before agent started")
			logger.Error("Caught", "signal", sig, "error", err)

		default:
			logger.Info("Caught", "signal", sig)
			cancel()
			return
		}
	}
}

// printUnified loads the configuration and prints the unified user sources
// as CUE text. It returns the exit code.
func (c *cmd) printUnified() int {
	opts := c.configLoadOpts
	opts.UnifiedText = true
	result, err := config.Load(opts)
	if err != nil {
		c.ui.Error(err.Error())
		return 1
	}
	for _, w := range result.Warnings {
		c.ui.Warn(w)
	}
	c.ui.Output(strings.TrimRight(result.UnifiedText, "\n"))
	return 0
}

func (c *cmd) Synopsis() string {
	return synopsis
}

func (c *cmd) Help() string {
	return c.help
}

const synopsis = "Runs an OpenMiso agent"

const help = `
Usage: miso agent [options]

  Starts the OpenMiso agent and runs until an interrupt is received. The
  agent represents a single node in a cluster.
`
