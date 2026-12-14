// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package proxy holds the "miso connect proxy" command. The command starts
// the built-in proxy. It can also register the proxy with the local agent.
package proxy

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"

	//nolint:gosec // G108: the -pprof-addr flag enables pprof on purpose. Without the flag, no server listens.
	_ "net/http/pprof"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/cli"
	"github.com/hashicorp/go-hclog"

	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	proxyImpl "github.com/infrashift/openmiso/connect/proxy"
	"github.com/infrashift/openmiso/logging"
)

// pprofReadHeaderTimeout is the time limit for the pprof server to read the
// headers of a request.
const pprofReadHeaderTimeout = 10 * time.Second

// New returns the "miso connect proxy" command. It writes to ui. The proxy
// stops when shutdownCh closes.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	ui = &cli.PrefixedUi{
		OutputPrefix: "==> ",
		InfoPrefix:   "    ",
		ErrorPrefix:  "==> ",
		Ui:           ui,
	}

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

	logger hclog.Logger

	// flags
	logLevel    string
	logJSON     bool
	proxyID     string
	sidecarFor  string
	pprofAddr   string
	service     string
	serviceAddr string
	upstreams   map[string]proxyImpl.UpstreamConfig
	listen      string
	register    bool
	registerID  string

	// test flags
	testNoStart bool // do not start the proxy, exit 0
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.flags.StringVar(&c.proxyID, "proxy-id", "",
		"The proxy's ID on the local agent.")

	c.flags.StringVar(&c.sidecarFor, "sidecar-for", "",
		"The ID of a service instance on the local agent that this proxy should "+
			"become a sidecar for. It requires that the proxy service is registered "+
			"with the agent as a connect-proxy with Proxy.DestinationServiceID set "+
			"to this value. If more than one such proxy is registered it will fail.")

	c.flags.StringVar(&c.logLevel, "log-level", "INFO",
		"Specifies the log level.")

	c.flags.BoolVar(&c.logJSON, "log-json", false,
		"Output logs in JSON format.")

	c.flags.StringVar(&c.pprofAddr, "pprof-addr", "",
		"Enable debugging via pprof. Providing a host:port (or just ':port') "+
			"enables profiling HTTP endpoints on that address.")

	c.flags.StringVar(&c.service, "service", "",
		"Name of the service this proxy is representing.")

	c.flags.Var((*FlagUpstreams)(&c.upstreams), "upstream",
		"Upstream service to support connecting to. The format should be "+
			"'name:addr', such as 'db:8181'. This will make 'db' available "+
			"on port 8181. This can be repeated multiple times.")

	c.flags.StringVar(&c.serviceAddr, "service-addr", "",
		"Address of the local service to proxy. Only useful if -listen "+
			"and -service are both set.")

	c.flags.StringVar(&c.listen, "listen", "",
		"Address to listen for inbound connections to the proxied service. "+
			"Must be specified with -service and -service-addr.")

	c.flags.BoolVar(&c.register, "register", false,
		"Self-register with the local OpenMiso agent. Only useful with "+
			"-listen.")

	c.flags.StringVar(&c.registerID, "register-id", "",
		"ID suffix for the service. Use this to disambiguate with other proxies.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run starts the proxy. It returns when the proxy stops.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}
	if len(c.flags.Args()) > 0 {
		c.UI.Error("Should have no non-flag arguments.")
		return 1
	}

	// Load the proxy ID and the sidecar target from the environment if the
	// flags do not set them.
	if c.proxyID == "" {
		c.proxyID = os.Getenv("CONNECT_PROXY_ID")
	}
	if c.sidecarFor == "" {
		c.sidecarFor = os.Getenv("CONNECT_SIDECAR_FOR")
	}

	logGate, ok := c.setupLogger()
	if !ok {
		return 1
	}
	c.startPprof()

	// Set up the OpenMiso client.
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	// Show this line first, because the config watcher shows more lines.
	c.UI.Output("OpenMiso Connect proxy starting...")
	return c.runProxy(client, logGate)
}

// setupLogger makes the logger of the command. The logs go to a gated
// writer. The command opens the gate when the proxy is ready. If an error
// occurs, setupLogger shows the error and returns false.
func (c *cmd) setupLogger() (*logging.GatedWriter, bool) {
	logConfig := logging.Config{
		LogLevel: c.logLevel,
		Name:     logging.Proxy,
		LogJSON:  c.logJSON,
	}

	logGate := &logging.GatedWriter{Writer: &cli.UiWriter{Ui: c.UI}}

	logger, err := logging.Setup(&logConfig, logGate)
	if err != nil {
		c.UI.Error(err.Error())
		return nil, false
	}
	c.logger = logger
	return logGate, true
}

// startPprof starts the pprof HTTP server if the -pprof-addr flag has a
// value. If the server cannot listen, the process stops.
func (c *cmd) startPprof() {
	if c.pprofAddr == "" {
		return
	}
	go func() {
		c.UI.Output(fmt.Sprintf("Starting pprof HTTP endpoints on "+
			"http://%s/debug/pprof", c.pprofAddr))
		srv := &http.Server{
			Addr:              c.pprofAddr,
			ReadHeaderTimeout: pprofReadHeaderTimeout,
		}
		log.Fatal(srv.ListenAndServe())
	}()
}

// runProxy makes the proxy, registers it if necessary and serves until the
// proxy stops. It returns the exit code of the command.
func (c *cmd) runProxy(client *api.Client, logGate *logging.GatedWriter) int {
	// Get the applicable configuration watcher.
	cfgWatcher, err := c.configWatcher(client)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error preparing configuration: %s", err))
		return 1
	}

	p, err := proxyImpl.New(client, cfgWatcher, c.logger)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed initializing proxy: %s", err))
		return 1
	}

	// Close the proxy when shutdownCh closes.
	go func() {
		<-c.shutdownCh
		p.Close()
	}()

	// Register the service if the user requested it.
	if c.register {
		monitor, err := c.registerMonitor(client)
		if err != nil {
			c.UI.Error(fmt.Sprintf("Failed initializing registration: %s", err))
			return 1
		}

		go monitor.Run()
		defer func() {
			if err := monitor.Close(); err != nil {
				c.logger.Warn("failed to close the registration monitor", "error", err)
			}
		}()
	}

	c.UI.Info("")
	c.UI.Output("Log data will now stream in as it occurs:\n")
	logGate.Flush()

	// Run the proxy, but not when a test sets testNoStart.
	if !c.testNoStart {
		if err := p.Serve(); err != nil {
			c.UI.Error(fmt.Sprintf("Failed running proxy: %s", err))
		}
	}

	c.UI.Output("OpenMiso Connect proxy shutdown")
	return 0
}

func (c *cmd) lookupServiceForSidecar(client *api.Client) (*api.AgentService, error) {
	return LookupServiceForSidecar(client, c.sidecarFor)
}

// LookupServiceForSidecar finds the local proxy registrations that are a
// sidecar for the given service. It returns a service only if exactly one
// connect proxy has `Proxy.DestinationServiceID` set to the service ID.
//
// The connect envoy command also uses this function.
func LookupServiceForSidecar(client *api.Client, sidecarFor string) (*api.AgentService, error) {
	svcs, err := client.Agent().Services()
	if err != nil {
		//nolint:staticcheck // ST1005: the commands write this text as their error line.
		return nil, fmt.Errorf("Failed looking up sidecar proxy info for %s: %w",
			sidecarFor, err)
	}

	var matched []*api.AgentService
	var matchedProxyIDs []string
	for _, svc := range svcs {
		if svc.Kind == api.ServiceKindConnectProxy && svc.Proxy != nil &&
			strings.EqualFold(svc.Proxy.DestinationServiceID, sidecarFor) {
			matched = append(matched, svc)
			matchedProxyIDs = append(matchedProxyIDs, svc.ID)
		}
	}

	if len(matched) == 0 {
		//nolint:staticcheck // ST1005: the commands write this text as their error line.
		return nil, fmt.Errorf("No sidecar proxy registered for %s", sidecarFor)
	}
	if len(matched) > 1 {
		//nolint:staticcheck // ST1005: the commands write this text as their error line.
		return nil, fmt.Errorf("More than one sidecar proxy registered for %s.\n"+
			"    Start proxy with -proxy-id and one of the following IDs: %s",
			sidecarFor, strings.Join(matchedProxyIDs, ", "))
	}
	return matched[0], nil
}

// LookupGatewayProxy finds the gateway service that the local agent has.
// If exactly one gateway exists, it returns that gateway. Otherwise it
// returns an error.
func LookupGatewayProxy(client *api.Client, kind api.ServiceKind) (*api.AgentService, error) {
	svcs, err := client.Agent().ServicesWithFilter(fmt.Sprintf("Kind == %#q", kind))
	if err != nil {
		//nolint:staticcheck // ST1005: the connect envoy command writes this text as its error line.
		return nil, fmt.Errorf("Failed looking up %s instances: %w", kind, err)
	}

	if len(svcs) > 1 {
		//nolint:staticcheck // ST1005: the connect envoy command writes this text as its error line.
		return nil, fmt.Errorf("Cannot lookup the %s's proxy ID because multiple are registered with the agent", kind)
	}
	for _, svc := range svcs {
		return svc, nil
	}
	//nolint:staticcheck // ST1005: the connect envoy command writes this text as its error line.
	return nil, fmt.Errorf("No %s services registered with this agent", kind)
}

// configWatcher returns the config watcher for the flags. With -proxy-id or
// -sidecar-for, the watcher gets the config from the agent. Otherwise the
// config comes from the flags.
func (c *cmd) configWatcher(client *api.Client) (proxyImpl.ConfigWatcher, error) {
	// Use the configured proxy ID.
	if c.proxyID != "" {
		c.UI.Info("Configuration mode: Agent API")
		c.UI.Info(fmt.Sprintf("          Proxy ID: %s", c.proxyID))
		return proxyImpl.NewAgentConfigWatcher(client, c.proxyID, c.logger)
	}

	if c.sidecarFor != "" {
		// The proxy is a sidecar. Find the proxy ID for the requested service.
		svc, err := c.lookupServiceForSidecar(client)
		if err != nil {
			return nil, err
		}
		c.proxyID = svc.ID

		c.UI.Info("Configuration mode: Agent API")
		c.UI.Info(fmt.Sprintf("    Sidecar for ID: %s", c.sidecarFor))
		c.UI.Info(fmt.Sprintf("          Proxy ID: %s", c.proxyID))
		return proxyImpl.NewAgentConfigWatcher(client, c.proxyID, c.logger)
	}

	// Otherwise, the flags give the service.
	if c.service == "" {
		//nolint:staticcheck // ST1005: the command writes this text in its error line.
		return nil, errors.New(
			"-service or -proxy-id must be specified so that proxy can " +
				"configure itself.")
	}

	c.UI.Info("Configuration mode: Flags")
	c.UI.Info(fmt.Sprintf("           Service: %s", c.service))

	upstreams := c.upstreamConfigs()
	listener, err := c.publicListener()
	if err != nil {
		return nil, err
	}

	return proxyImpl.NewStaticConfigWatcher(&proxyImpl.Config{
		ProxiedServiceName: c.service,
		PublicListener:     listener,
		Upstreams:          upstreams,
	}), nil
}

// upstreamConfigs returns the upstreams of the flags as a slice. The order
// of the slice is the alphabetical order of the upstream names. So the
// result is deterministic, and the tests can compare the upstream values.
func (c *cmd) upstreamConfigs() []proxyImpl.UpstreamConfig {
	upstreamKeys := make([]string, 0, len(c.upstreams))
	for k := range c.upstreams {
		upstreamKeys = append(upstreamKeys, k)
	}
	sort.Strings(upstreamKeys)
	upstreams := make([]proxyImpl.UpstreamConfig, 0, len(c.upstreams))
	for _, k := range upstreamKeys {
		config := c.upstreams[k]

		addr := config.LocalBindSocketPath
		if addr == "" {
			addr = fmt.Sprintf(
				"%s:%d",
				config.LocalBindAddress, config.LocalBindPort)
		}

		c.UI.Info(fmt.Sprintf(
			"          Upstream: %s => %s",
			k, addr))
		upstreams = append(upstreams, config)
	}
	return upstreams
}

// publicListener returns the public listener config from the -listen flag.
// Without the -listen flag, the command disables the listener.
func (c *cmd) publicListener() (proxyImpl.PublicListenerConfig, error) {
	var listener proxyImpl.PublicListenerConfig
	if c.listen == "" {
		c.UI.Info("   Public listener: Disabled")
		return listener, nil
	}

	host, port, err := c.listenParts()
	if err != nil {
		return listener, err
	}

	if c.serviceAddr == "" {
		//nolint:staticcheck // ST1005: the command writes this text in its error line.
		return listener, errors.New(
			"-service-addr must be specified with -listen so the proxy " +
				"knows the backend service address.")
	}

	c.UI.Info(fmt.Sprintf("   Public listener: %s:%d => %s", host, port, c.serviceAddr))
	listener.BindAddress = host
	listener.BindPort = port
	listener.LocalServiceAddress = c.serviceAddr
	return listener, nil
}

// registerMonitor returns the registration monitor. The monitor is ready to
// start.
func (c *cmd) registerMonitor(client *api.Client) (*RegisterMonitor, error) {
	if c.service == "" || c.listen == "" {
		return nil, fmt.Errorf("-register may only be specified with -service and -listen")
	}

	host, port, err := c.listenParts()
	if err != nil {
		return nil, err
	}

	m := NewRegisterMonitor(c.logger)
	m.Logger = c.logger
	m.Client = client
	m.Service = c.service
	m.IDSuffix = c.registerID
	m.LocalAddress = host
	m.LocalPort = port
	return m, nil
}

// listenParts returns the host and port parts of the -listen flag. The
// -listen flag must have a value before a call to this function.
func (c *cmd) listenParts() (host string, port int, err error) {
	host, portRaw, err := net.SplitHostPort(c.listen)
	if err != nil {
		return "", 0, err
	}

	port64, err := strconv.ParseInt(portRaw, 0, 0)
	if err != nil {
		return "", 0, err
	}

	return host, int(port64), nil
}

// Synopsis returns the short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the full help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Runs an OpenMiso Connect proxy"
	help     = `
Usage: miso connect proxy [options]

  Starts an OpenMiso Connect proxy and runs until an interrupt is received.
  The proxy can be used to accept inbound connections for a service,
  wrap outbound connections to upstream services, or both. This enables
  a non-Connect-aware application to use Connect.

  The proxy requires service:write permissions for the service it represents.
  The token may be passed via the CLI or the MISO_HTTP_TOKEN environment
  variable.

  OpenMiso can automatically start and manage this proxy by specifying the
  "proxy" configuration within your service definition.

  The example below shows how to start a local proxy for establishing outbound
  connections to "db" representing the frontend service. Once running, any
  process that creates a TCP connection to the specified port (8181) will
  establish a mutual TLS connection to "db" identified as "frontend".

    $ miso connect proxy -service frontend -upstream db:8181

  The next example starts a local proxy that also accepts inbound connections
  on port 8443, authorizes the connection, then proxies it to port 8080:

    $ miso connect proxy \
        -service frontend \
        -service-addr 127.0.0.1:8080 \
        -listen ':8443'

  A proxy can accept both inbound connections as well as proxy to upstream
  services by specifying both the "-listen" and "-upstream" flags.

`
)
