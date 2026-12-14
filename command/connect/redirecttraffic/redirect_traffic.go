// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package redirecttraffic holds the "miso connect redirect-traffic" command.
package redirecttraffic

import (
	"flag"
	"fmt"
	"net"
	"strconv"

	"github.com/go-viper/mapstructure/v2"
	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/sdk/iptables"
)

// New returns the "miso connect redirect-traffic" command. It writes to ui.
func New(ui cli.Ui) *cmd {
	ui = &cli.PrefixedUi{
		OutputPrefix: "==> ",
		InfoPrefix:   "    ",
		ErrorPrefix:  "==> ",
		Ui:           ui,
	}

	c := &cmd{
		UI: ui,
	}
	c.init()
	return c
}

type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	http   *flags.HTTPFlags
	help   string
	client *api.Client

	// Flags.
	nodeName             string
	consulDNSIP          string
	consulDNSPort        int
	proxyUID             string
	proxyID              string
	proxyInboundPort     int
	proxyOutboundPort    int
	excludeInboundPorts  []string
	excludeOutboundPorts []string
	excludeOutboundCIDRs []string
	excludeUIDs          []string
	netNS                string
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.flags.StringVar(&c.nodeName, "node-name", "",
		"The node name where the proxy service is registered. It requires proxy-id to be specified. This is needed if running in an environment without client agents.")
	c.flags.StringVar(&c.consulDNSIP, "miso-dns-ip", "", "The IP address of the OpenMiso DNS server. When you give it, the rules send the DNS queries to OpenMiso.")
	c.flags.IntVar(&c.consulDNSPort, "miso-dns-port", 0, "The port of the OpenMiso DNS server. When you give it, the rules send the DNS queries to OpenMiso.")
	c.flags.StringVar(&c.proxyUID, "proxy-uid", "", "The user ID of the proxy to exclude from traffic redirection.")
	c.flags.StringVar(&c.proxyID, "proxy-id", "", "The service ID of the proxy service registered with OpenMiso.")
	c.flags.IntVar(&c.proxyInboundPort, "proxy-inbound-port", 0, "The inbound port that the proxy is listening on.")
	c.flags.IntVar(&c.proxyOutboundPort, "proxy-outbound-port", iptables.DefaultTProxyOutboundPort,
		"The outbound port that the proxy is listening on. When not provided, 15001 is used by default.")
	c.flags.Var((*flags.AppendSliceValue)(&c.excludeInboundPorts), "exclude-inbound-port",
		"Inbound port to exclude from traffic redirection. May be provided multiple times.")
	c.flags.Var((*flags.AppendSliceValue)(&c.excludeOutboundPorts), "exclude-outbound-port",
		"Outbound port to exclude from traffic redirection. May be provided multiple times.")
	c.flags.Var((*flags.AppendSliceValue)(&c.excludeOutboundCIDRs), "exclude-outbound-cidr",
		"Outbound CIDR to exclude from traffic redirection. May be provided multiple times.")
	c.flags.Var((*flags.AppendSliceValue)(&c.excludeUIDs), "exclude-uid",
		"Additional user ID to exclude from traffic redirection. May be provided multiple times.")
	c.flags.StringVar(&c.netNS, "netns", "", "The network namespace where traffic redirection rules should apply. "+
		"This must be a path to the network namespace, e.g. /var/run/netns/foo.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run applies the iptables rules that send the traffic through the proxy.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to parse args: %v", err))
		return 1
	}

	if c.proxyUID == "" {
		c.UI.Error("-proxy-uid is required")
		return 1
	}

	if c.proxyID == "" && c.proxyInboundPort == 0 {
		c.UI.Error("either -proxy-id or -proxy-inbound-port are required")
		return 1
	}

	if c.proxyID != "" && (c.proxyInboundPort != 0 || c.proxyOutboundPort != iptables.DefaultTProxyOutboundPort) {
		c.UI.Error("-proxy-inbound-port or -proxy-outbound-port cannot be provided together with -proxy-id. " +
			"Proxy's inbound and outbound ports are retrieved from the proxy's configuration instead.")
		return 1
	}

	cfg, err := c.generateConfigFromFlags()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Failed to create configuration to apply traffic redirection rules: %s", err))
		return 1
	}

	err = iptables.Setup(cfg)
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error setting up traffic redirection rules: %s", err.Error()))
		return 1
	}

	c.UI.Info("Successfully applied traffic redirection rules")
	return 0
}

// Synopsis returns the short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the full help text of the command.
func (c *cmd) Help() string {
	return c.help
}

// trafficRedirectProxyConfig is a part of xds/config.go. It has only the
// values of Proxy.Config that the traffic redirect rules use.
type trafficRedirectProxyConfig struct {
	BindPort           int    `mapstructure:"bind_port"`
	PrometheusBindAddr string `mapstructure:"envoy_prometheus_bind_addr"`
	StatsBindAddr      string `mapstructure:"envoy_stats_bind_addr"`
}

// generateConfigFromFlags makes the iptables.Config from the command flags.
func (c *cmd) generateConfigFromFlags() (iptables.Config, error) {
	cfg := iptables.Config{
		ConsulDNSIP:       c.consulDNSIP,
		ConsulDNSPort:     c.consulDNSPort,
		ProxyUserID:       c.proxyUID,
		ProxyInboundPort:  c.proxyInboundPort,
		ProxyOutboundPort: c.proxyOutboundPort,
		NetNS:             c.netNS,
	}

	// When the command has a proxy ID, the values come from the service
	// registration of the proxy in OpenMiso.
	if c.proxyID != "" {
		if err := c.applyProxyConfig(&cfg); err != nil {
			return iptables.Config{}, err
		}
	}

	cfg.ExcludeInboundPorts = append(cfg.ExcludeInboundPorts, c.excludeInboundPorts...)
	cfg.ExcludeOutboundPorts = append(cfg.ExcludeOutboundPorts, c.excludeOutboundPorts...)
	cfg.ExcludeOutboundCIDRs = append(cfg.ExcludeOutboundCIDRs, c.excludeOutboundCIDRs...)
	cfg.ExcludeUIDs = append(cfg.ExcludeUIDs, c.excludeUIDs...)

	return cfg, nil
}

// applyProxyConfig sets the ports in cfg from the service registration of
// the proxy.
func (c *cmd) applyProxyConfig(cfg *iptables.Config) error {
	svc, err := c.fetchProxyService()
	if err != nil {
		return err
	}
	if svc.Proxy == nil {
		return fmt.Errorf("service %s is not a proxy service", c.proxyID)
	}

	// Decode the opaque config of the proxy. The traffic redirect rules use
	// some of its values.
	var trCfg trafficRedirectProxyConfig
	if err = mapstructure.WeakDecode(svc.Proxy.Config, &trCfg); err != nil {
		return fmt.Errorf("failed parsing Proxy.Config: %w", err)
	}

	// Set the inbound port of the proxy.
	cfg.ProxyInboundPort = svc.Port
	if trCfg.BindPort != 0 {
		cfg.ProxyInboundPort = trCfg.BindPort
	}

	// Set the outbound port of the proxy.
	cfg.ProxyOutboundPort = iptables.DefaultTProxyOutboundPort
	if svc.Proxy.TransparentProxy != nil && svc.Proxy.TransparentProxy.OutboundListenerPort != 0 {
		cfg.ProxyOutboundPort = svc.Proxy.TransparentProxy.OutboundListenerPort
	}

	ports, err := c.proxyExcludedInboundPorts(svc, &trCfg)
	if err != nil {
		return err
	}
	cfg.ExcludeInboundPorts = append(cfg.ExcludeInboundPorts, ports...)
	return nil
}

// fetchProxyService gets the service registration of the proxy. Without a
// node name, it gets the registration from the local agent. With a node
// name, it gets the registration from the catalog.
func (c *cmd) fetchProxyService() (*api.AgentService, error) {
	if c.client == nil {
		client, err := c.http.APIClient()
		if err != nil {
			return nil, fmt.Errorf("error creating OpenMiso API client: %w", err)
		}
		c.client = client
	}

	if c.nodeName == "" {
		svc, _, err := c.client.Agent().Service(c.proxyID, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch proxy service from OpenMiso Agent: %w", err)
		}
		if svc == nil {
			return nil, fmt.Errorf("proxy service with ID %q not found", c.proxyID)
		}
		return svc, nil
	}

	svcList, _, err := c.client.Catalog().NodeServiceList(c.nodeName, &api.QueryOptions{
		Filter:             fmt.Sprintf("ID == %q", c.proxyID),
		MergeCentralConfig: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch proxy service from OpenMiso: %w", err)
	}
	if svcList == nil || len(svcList.Services) < 1 {
		return nil, fmt.Errorf("proxy service with ID %q not found", c.proxyID)
	}
	if len(svcList.Services) > 1 {
		return nil, fmt.Errorf("expected to find only one proxy service with ID %q, but more were found", c.proxyID)
	}
	return svcList.Services[0], nil
}

// proxyExcludedInboundPorts returns the proxy ports that the inbound
// redirect rules must not change. These are the metrics ports, the expose
// ports and the exposed check ports.
func (c *cmd) proxyExcludedInboundPorts(svc *api.AgentService, trCfg *trafficRedirectProxyConfig) ([]string, error) {
	ports, err := metricsPorts(trCfg)
	if err != nil {
		return nil, err
	}

	// Exclude the ListenerPort of each Expose path from the inbound rules.
	for _, exposePath := range svc.Proxy.Expose.Paths {
		if exposePath.ListenerPort != 0 {
			ports = append(ports, strconv.Itoa(exposePath.ListenerPort))
		}
	}

	// Exclude the exposed health check ports when Proxy.Expose.Checks is
	// true. The command does this only without a node name, because it gets
	// the checks from the local agent.
	if svc.Proxy.Expose.Checks && c.nodeName == "" {
		checkPorts, err := c.exposedCheckPorts(svc.Proxy.DestinationServiceName)
		if err != nil {
			return nil, err
		}
		ports = append(ports, checkPorts...)
	}
	return ports, nil
}

// metricsPorts returns the ports of envoy_prometheus_bind_addr and
// envoy_stats_bind_addr. The inbound rules must not change these ports.
func metricsPorts(trCfg *trafficRedirectProxyConfig) ([]string, error) {
	var ports []string
	if trCfg.PrometheusBindAddr != "" {
		_, port, err := net.SplitHostPort(trCfg.PrometheusBindAddr)
		if err != nil {
			return nil, fmt.Errorf("failed parsing host and port from envoy_prometheus_bind_addr: %w", err)
		}
		ports = append(ports, port)
	}
	if trCfg.StatsBindAddr != "" {
		_, port, err := net.SplitHostPort(trCfg.StatsBindAddr)
		if err != nil {
			return nil, fmt.Errorf("failed parsing host and port from envoy_stats_bind_addr: %w", err)
		}
		ports = append(ports, port)
	}
	return ports, nil
}

// exposedCheckPorts returns the exposed ports of the agent health checks of
// the destination service.
func (c *cmd) exposedCheckPorts(serviceName string) ([]string, error) {
	checks, err := c.client.Agent().ChecksWithFilter(fmt.Sprintf("ServiceName == %q", serviceName))
	if err != nil {
		return nil, err
	}
	var ports []string
	for _, check := range checks {
		if check.ExposedPort != 0 {
			ports = append(ports, strconv.Itoa(check.ExposedPort))
		}
	}
	return ports, nil
}

const (
	synopsis = "Applies iptables rules for traffic redirection"
	help     = `
Usage: miso connect redirect-traffic [options]

  Applies iptables rules for inbound and outbound traffic redirection.

  Requires that the iptables command line utility is installed.

  Examples:

    $ miso connect redirect-traffic -proxy-uid 1234 -proxy-id web

    $ miso connect redirect-traffic -proxy-uid 1234 -proxy-inbound-port 20000
`
)
