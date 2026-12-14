// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package envoy holds the "miso connect envoy" command. The command makes the
// bootstrap configuration of Envoy. It can also start Envoy with this
// configuration.
package envoy

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/hashicorp/cli"
	"github.com/hashicorp/go-version"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/agent/xds"
	"github.com/infrashift/openmiso/agent/xds/accesslogs"
	"github.com/infrashift/openmiso/api"
	proxyCmd "github.com/infrashift/openmiso/command/connect/proxy"
	"github.com/infrashift/openmiso/command/flags"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/ipaddr"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/tlsutil"
)

// New returns the "miso connect envoy" command. It writes to ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

// DefaultAdminAccessLogPath is the default value of the
// -admin-access-log-path flag.
const DefaultAdminAccessLogPath = "/dev/null"

// dialTimeout is the time limit of the test connection to the xDS address.
const dialTimeout = 3 * time.Second

type cmd struct {
	UI     cli.Ui
	flags  *flag.FlagSet
	http   *flags.HTTPFlags
	help   string
	client *api.Client
	logger *slog.Logger

	// The values of the flags.
	meshGateway              bool
	gateway                  string
	proxyID                  string
	nodeName                 string
	sidecarFor               string
	adminAccessLogPath       string
	adminBind                string
	envoyBin                 string
	bootstrap                bool
	disableCentralConfig     bool
	grpcAddr                 string
	grpcCAFile               string
	grpcCAPath               string
	envoyVersion             string
	prometheusBackendPort    string
	prometheusScrapePath     string
	prometheusCAFile         string
	prometheusCAPath         string
	prometheusCertFile       string
	prometheusKeyFile        string
	ignoreEnvoyCompatibility bool
	enableLogging            bool

	// The data for the registration of a gateway.
	register           bool
	lanAddress         ServiceAddressValue
	wanAddress         ServiceAddressValue
	deregAfterCritical string
	bindAddresses      ServiceAddressMapValue
	exposeServers      bool
	omitDeprecatedTags bool

	envoyReadyBindAddress string
	envoyReadyBindPort    int

	gatewaySvcName string
	gatewayKind    api.ServiceKind

	// dialer opens the test connection to the xDS address. The tests replace
	// it.
	dialer contextDialer
}

// contextDialer opens a network connection. A *net.Dialer is a
// contextDialer.
type contextDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

const meshGatewayVal = "mesh"

// gatewayKindOf returns the service kind of a gateway type name. The bool is
// false when the name is not a known gateway type.
func gatewayKindOf(name string) (api.ServiceKind, bool) {
	switch name {
	case "api":
		return api.ServiceKindAPIGateway, true
	case meshGatewayVal:
		return api.ServiceKindMeshGateway, true
	case "terminating":
		return api.ServiceKindTerminatingGateway, true
	case "ingress":
		return api.ServiceKindIngressGateway, true
	default:
		return "", false
	}
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)

	c.initProxyFlags()
	c.initEnvoyFlags()
	c.initGatewayFlags()
	c.initPrometheusFlags()

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.MultiTenancyFlags())
	c.help = flags.Usage(help, c.flags)

	c.dialer = &net.Dialer{Timeout: dialTimeout}
}

// initProxyFlags adds the flags that find the proxy and the agent.
func (c *cmd) initProxyFlags() {
	c.flags.StringVar(&c.proxyID, "proxy-id", os.Getenv("CONNECT_PROXY_ID"),
		"The proxy's ID on the local agent.")

	c.flags.StringVar(&c.nodeName, "node-name", "",
		"[Experimental] The node name where the proxy service is registered. It requires proxy-id to be specified. ")

	c.flags.StringVar(&c.sidecarFor, "sidecar-for", os.Getenv("CONNECT_SIDECAR_FOR"),
		"The ID of a service instance on the local agent that this proxy should "+
			"become a sidecar for. It requires that the proxy service is registered "+
			"with the agent as a connect-proxy with Proxy.DestinationServiceID set "+
			"to this value. If more than one such proxy is registered it will fail.")

	c.flags.BoolVar(&c.disableCentralConfig, "no-central-config", false,
		"By default the proxy's bootstrap configuration can be customized "+
			"centrally. This requires that the command run on the same agent as the "+
			"proxy will and that the agent is reachable when the command is run. In "+
			"cases where either assumption is violated this flag will prevent the "+
			"command attempting to resolve config from the local agent.")

	c.flags.StringVar(&c.grpcAddr, "grpc-addr", os.Getenv(api.GRPCAddrEnvName),
		"Set the agent's gRPC address and port (in http(s)://host:port format). "+
			"Alternatively, you can specify MISO_GRPC_ADDR in ENV.")

	c.flags.StringVar(&c.grpcCAFile, "grpc-ca-file", os.Getenv(api.GRPCCAFileEnvName),
		"Path to a CA file to use for TLS when communicating with the OpenMiso agent through xDS. This "+
			"can also be specified via the MISO_GRPC_CACERT environment variable.")

	c.flags.StringVar(&c.grpcCAPath, "grpc-ca-path", os.Getenv(api.GRPCCAPathEnvName),
		"Path to a directory of CA certificates to use for TLS when communicating "+
			"with the OpenMiso agent through xDS. This can also be specified via the "+
			"MISO_GRPC_CAPATH environment variable.")

	c.flags.BoolVar(&c.enableLogging, "enable-config-gen-logging", false,
		"Output debug log messages during config generation")
}

// initEnvoyFlags adds the flags that control Envoy and its bootstrap.
func (c *cmd) initEnvoyFlags() {
	c.flags.StringVar(&c.envoyBin, "envoy-binary", "",
		"The full path to the envoy binary to run. By default will just search "+
			"$PATH. Ignored if -bootstrap is used.")

	c.flags.StringVar(&c.adminAccessLogPath, "admin-access-log-path", DefaultAdminAccessLogPath,
		"DEPRECATED: use proxy-defaults.accessLogs to set Envoy access logs.")

	c.flags.StringVar(&c.adminBind, "admin-bind", "localhost:19000",
		"The address:port to start envoy's admin server on. Envoy requires this "+
			"but care must be taken to ensure it's not exposed to an untrusted network "+
			"as it has full control over the secrets and config of the proxy.")

	c.flags.BoolVar(&c.bootstrap, "bootstrap", false,
		"Generate the bootstrap.json but don't exec envoy")

	// The command does not use this flag. The flag stays for old scripts.
	c.flags.StringVar(&c.envoyVersion, "envoy-version", xdscommon.EnvoyVersions()[0],
		"This is a legacy flag that is currently not used but was formerly used to set the "+
			"version for the envoy binary that gets invoked by OpenMiso. This is no longer "+
			"necessary as OpenMiso will invoke the binary at a path set by -envoy-binary "+
			"or whichever envoy binary it finds in $PATH")

	c.flags.StringVar(&c.envoyReadyBindAddress, "envoy-ready-bind-address", "",
		"The address on which Envoy's readiness probe is available.")
	c.flags.IntVar(&c.envoyReadyBindPort, "envoy-ready-bind-port", 0,
		"The port on which Envoy's readiness probe is available.")

	c.flags.BoolVar(&c.omitDeprecatedTags, "omit-deprecated-tags", false,
		"In OpenMiso 1.9.0 the format of metric tags for Envoy clusters was updated from consul.[service|dc|...] to "+
			"miso.destination.[service|dc|...]. The old tags were preserved for backward compatibility, "+
			"but can be disabled with this flag.")

	c.flags.BoolVar(&c.ignoreEnvoyCompatibility, "ignore-envoy-compatibility", false,
		"If set to `true`, this flag ignores the Envoy version compatibility check. We recommend setting this "+
			"flag to `false` to ensure compatibility with Envoy and prevent potential issues. "+
			"Default is `false`.")
}

// initGatewayFlags adds the flags for the gateways and their registration.
func (c *cmd) initGatewayFlags() {
	// The -gateway flag replaces this flag.
	c.flags.BoolVar(&c.meshGateway, "mesh-gateway", false,
		"Configure Envoy as a Mesh Gateway.")

	c.flags.StringVar(&c.gateway, "gateway", "",
		"The type of gateway to register. One of: terminating, ingress, or mesh")

	c.flags.BoolVar(&c.register, "register", false,
		"Register a new gateway service before configuring and starting Envoy")

	c.flags.Var(&c.lanAddress, "address",
		"LAN address to advertise in the gateway service registration")

	c.flags.Var(&c.wanAddress, "wan-address",
		"WAN address to advertise in the gateway service registration. For ingress gateways, "+
			"only an IP address (without a port) is required.")

	c.flags.Var(&c.bindAddresses, "bind-address", "Bind "+
		"address to use instead of the default binding rules given as `<name>=<ip>:<port>` "+
		"pairs. This flag may be specified multiple times to add multiple bind addresses.")

	c.flags.StringVar(&c.gatewaySvcName, "service", "",
		"Service name to use for the registration")

	c.flags.BoolVar(&c.exposeServers, "expose-servers", false,
		"Expose the servers for WAN federation via this mesh gateway")

	c.flags.StringVar(&c.deregAfterCritical, "deregister-after-critical", "6h",
		"The amount of time the gateway services health check can be failing before being deregistered")
}

// initPrometheusFlags adds the flags for the Prometheus metrics endpoint.
func (c *cmd) initPrometheusFlags() {
	c.flags.StringVar(&c.prometheusBackendPort, "prometheus-backend-port", "",
		"Sets the backend port for the 'prometheus_backend' cluster that envoy_prometheus_bind_addr will point to. "+
			"Without this flag, envoy_prometheus_bind_addr would point to the 'self_admin' cluster where Envoy metrics are exposed. "+
			"The metrics merging feature in consul-k8s uses this to point to the merged metrics endpoint combining Envoy and service metrics. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")

	c.flags.StringVar(&c.prometheusScrapePath, "prometheus-scrape-path", "/metrics",
		"Sets the path where Envoy will expose metrics on envoy_prometheus_bind_addr listener. "+
			"For example, if envoy_prometheus_bind_addr is 0.0.0.0:20200, and this flag is "+
			"set to /scrape-metrics, prometheus metrics would be scrapeable at "+
			"0.0.0.0:20200/scrape-metrics. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")

	c.flags.StringVar(&c.prometheusCAFile, "prometheus-ca-file", "",
		"Path to a CA file for Envoy to use when serving TLS on the Prometheus metrics endpoint. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")
	c.flags.StringVar(&c.prometheusCAPath, "prometheus-ca-path", "",
		"Path to a directory of CA certificates for Envoy to use when serving the Prometheus metrics endpoint. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")
	c.flags.StringVar(&c.prometheusCertFile, "prometheus-cert-file", "",
		"Path to a certificate file for Envoy to use when serving TLS on the Prometheus metrics endpoint. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")
	c.flags.StringVar(&c.prometheusKeyFile, "prometheus-key-file", "",
		"Path to a private key file for Envoy to use when serving TLS on the Prometheus metrics endpoint. "+
			"Only applicable when envoy_prometheus_bind_addr is set in proxy config.")
}

// canBindInternal tells if addr is one of the addresses in ifAddrs. The unit
// tests give a constant list of addresses.
func canBindInternal(addr string, ifAddrs []net.Addr) bool {
	if addr == "" {
		return false
	}

	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}

	ipStr := ip.String()

	for _, addr := range ifAddrs {
		switch v := addr.(type) {
		case *net.IPNet:
			if v.IP.String() == ipStr {
				return true
			}
		default:
			if addr.String() == ipStr {
				return true
			}
		}
	}

	return false
}

func canBind(addr api.ServiceAddress) bool {
	ifAddrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}

	return canBindInternal(addr.Address, ifAddrs)
}

// Run parses the flags and runs the command.
func (c *cmd) Run(args []string) int {
	if err := c.flags.Parse(args); err != nil {
		return 1
	}

	// Make the client of the agent.
	var err error
	c.client, err = c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}

	return c.run(c.flags.Args())
}

// run does the work of the command. args holds the arguments for Envoy.
func (c *cmd) run(args []string) int {
	level := new(slog.LevelVar)
	level.Set(logging.LevelOff)
	if c.enableLogging {
		level.Set(slog.LevelDebug)
	}
	c.logger = slog.New(logging.NewHandler(os.Stderr, &logging.HandlerOptions{Level: level}))
	c.logger.Debug("Starting Envoy config generation")

	if !c.checkFlags() {
		return 1
	}

	svcForSidecar, ok := c.resolveProxyID()
	if !ok {
		return 1
	}

	if !c.checkPrometheusTLS() {
		return 1
	}

	if c.register && !c.registerGateway(svcForSidecar) {
		return 1
	}

	if c.adminAccessLogPath != DefaultAdminAccessLogPath {
		c.UI.Warn("-admin-access-log-path is deprecated and will be removed in a future version of OpenMiso. " +
			"Configure access logging with proxy-defaults.accessLogs.")
	}

	c.logger.Debug("Generating bootstrap config")
	bootstrapJSON, err := c.generateConfig()
	if err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	if c.bootstrap {
		// Write the bootstrap only. Do not start Envoy.
		c.logger.Debug("Outputting bootstrap config")
		c.UI.Output(string(bootstrapJSON))
		return 0
	}

	return c.runEnvoy(args, bootstrapJSON)
}

// checkFlags examines the gateway flags and sets the gateway kind. It writes
// an error and returns false when the flags are not correct.
func (c *cmd) checkFlags() bool {
	if c.nodeName != "" && c.proxyID == "" {
		c.UI.Error("'-node-name' requires '-proxy-id'")
		return false
	}

	// The -mesh-gateway flag is an old name for "-gateway mesh".
	if c.meshGateway && c.gateway != "" {
		c.UI.Error("The mesh-gateway flag is deprecated and cannot be used alongside the gateway flag")
		return false
	}
	if c.meshGateway {
		c.gateway = meshGatewayVal
	}

	if c.exposeServers && c.gateway != meshGatewayVal {
		c.UI.Error("'-expose-servers' can only be used for mesh gateways")
		return false
	}
	if c.exposeServers && !c.register {
		c.UI.Error("'-expose-servers' requires '-register'")
		return false
	}

	return c.setGatewayKind()
}

// setGatewayKind sets the gateway kind from the -gateway flag. The kind is
// necessary also when the command does not register the gateway.
func (c *cmd) setGatewayKind() bool {
	if c.gateway == "" {
		return true
	}
	kind, ok := gatewayKindOf(c.gateway)
	if !ok {
		c.UI.Error("Gateway must be one of: api, terminating, mesh, or ingress")
		return false
	}
	c.gatewayKind = kind

	if c.gatewaySvcName == "" {
		c.gatewaySvcName = string(c.gatewayKind)
	}
	return true
}

// resolveProxyID finds the proxy ID when the -proxy-id flag is empty. It
// returns the sidecar proxy service when the command finds it from the
// -sidecar-for flag. Else the service is nil. The bool is false after an
// error.
func (c *cmd) resolveProxyID() (*api.AgentService, bool) {
	var svcForSidecar *api.AgentService
	if c.proxyID == "" {
		switch {
		case c.sidecarFor != "":
			svc, err := proxyCmd.LookupServiceForSidecar(c.client, c.sidecarFor)
			if err != nil {
				c.UI.Error(err.Error())
				return nil, false
			}
			svcForSidecar = svc
			c.proxyID = svc.ID

		case c.gateway != "" && !c.register:
			gatewaySvc, err := proxyCmd.LookupGatewayProxy(c.client, c.gatewayKind)
			if err != nil {
				c.UI.Error(err.Error())
				return nil, false
			}
			c.proxyID = gatewaySvc.ID
			c.gatewaySvcName = gatewaySvc.Service

		case c.gateway != "" && c.register:
			c.proxyID = c.gatewaySvcName
		}
		c.logger.Debug("Set Proxy ID", "proxy-id", c.proxyID)
	}
	if c.proxyID == "" {
		c.UI.Error("No proxy ID specified. One of -proxy-id, -sidecar-for, or -gateway is " +
			"required")
		return nil, false
	}
	return svcForSidecar, true
}

// checkPrometheusTLS makes sure that the user gives all of the CA, the
// certificate and the key of the Prometheus endpoint, or none of them.
func (c *cmd) checkPrometheusTLS() bool {
	anySet := c.prometheusKeyFile != "" || c.prometheusCertFile != "" ||
		c.prometheusCAFile != "" || c.prometheusCAPath != ""
	allSet := c.prometheusKeyFile != "" && c.prometheusCertFile != "" &&
		(c.prometheusCAFile != "" || c.prometheusCAPath != "")
	if anySet && !allSet {
		c.UI.Error("Must provide a CA (-prometheus-ca-file or -prometheus-ca-path) as well as " +
			"-prometheus-cert-file and -prometheus-key-file to enable TLS for prometheus metrics")
		return false
	}
	return true
}

// registerGateway registers the gateway service with the local agent.
// svcForSidecar is the sidecar proxy service that the command found, or nil.
func (c *cmd) registerGateway(svcForSidecar *api.AgentService) bool {
	if c.nodeName != "" {
		c.UI.Error("'-register' cannot be used with '-node-name'")
		return false
	}
	if c.gateway == "" {
		c.UI.Error("Auto-Registration can only be used for gateways")
		return false
	}

	svc, err := c.proxyRegistration(svcForSidecar)
	if err != nil {
		c.UI.Error(err.Error())
		return false
	}

	if err := c.client.Agent().ServiceRegister(svc); err != nil {
		c.UI.Error(fmt.Sprintf("Error registering service %q: %s", svc.Name, err))
		return false
	}
	c.logger.Debug("Proxy registration complete")

	if !c.bootstrap {
		// The JSON bootstrap must be the only text on stdout. So the command
		// writes this line only when it does not write the bootstrap.
		c.UI.Info(fmt.Sprintf("Registered service: %s", svc.Name))
	}
	return true
}

// runEnvoy finds the Envoy binary, examines its version and starts it.
func (c *cmd) runEnvoy(args []string, bootstrapJSON []byte) int {
	c.logger.Debug("Finding envoy binary")
	binary, err := c.findBinary()
	if err != nil {
		c.UI.Error("Couldn't find envoy binary: " + err.Error())
		return 1
	}

	if !c.ignoreEnvoyCompatibility && !c.checkEnvoyVersion(binary) {
		return 1
	}

	c.logger.Debug("Executing envoy binary")
	if err := execEnvoy(binary, nil, args, bootstrapJSON); err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	return 0
}

// checkEnvoyVersion returns false when the version of the Envoy binary is
// not supported, or when the command cannot get the version.
func (c *cmd) checkEnvoyVersion(binary string) bool {
	v, err := execEnvoyVersion(binary)
	if err != nil {
		c.UI.Warn("Couldn't get envoy version for compatibility check: " + err.Error())
		return false
	}

	ec, err := checkEnvoyVersionCompatibility(v, xdscommon.UnsupportedEnvoyVersions)
	if err != nil {
		c.UI.Warn("There was an error checking the compatibility of the envoy version: " + err.Error())
		return true
	}
	if !ec.isCompatible {
		c.UI.Error(fmt.Sprintf("Envoy version %s is not supported. If there is a reason you need to use "+
			"this version of envoy use the ignore-envoy-compatibility flag. Using an unsupported version of Envoy "+
			"is not recommended and your experience may vary. For more information on compatibility "+
			"see https://developer.hashicorp.com/consul/docs/connect/proxies/envoy#envoy-and-consul-client-agent", ec.versionIncompatible))
		return false
	}
	return true
}

// proxyRegistration returns the registration of the gateway service.
// svcForSidecar is the sidecar proxy service that the command found, or nil.
func (c *cmd) proxyRegistration(svcForSidecar *api.AgentService) (*api.AgentServiceRegistration, error) {
	taggedAddrs := make(map[string]api.ServiceAddress)
	lanAddr := c.lanAddress.Value()
	if lanAddr.Address != "" {
		taggedAddrs[structs.TaggedAddressLAN] = lanAddr
	}

	wanAddr := c.wanAddress.Value()
	if wanAddr.Address != "" {
		taggedAddrs[structs.TaggedAddressWAN] = wanAddr
	}

	proxyConf, err := c.gatewayProxyConfig(lanAddr, wanAddr)
	if err != nil {
		return nil, err
	}

	var meta map[string]string
	if c.exposeServers {
		meta = map[string]string{structs.MetaWANFederationKey: "1"}
	}

	// When the command registers the proxy of a service, the registration
	// gets the locality of that proxy, if it has a locality.
	var locality *api.Locality
	if c.sidecarFor != "" && svcForSidecar != nil {
		locality = svcForSidecar.Locality
	}

	return &api.AgentServiceRegistration{
		Kind:            c.gatewayKind,
		Name:            c.gatewaySvcName,
		ID:              c.proxyID,
		Address:         lanAddr.Address,
		Port:            lanAddr.Port,
		Meta:            meta,
		TaggedAddresses: taggedAddrs,
		Proxy:           proxyConf,
		Check:           c.gatewayCheck(lanAddr),
		Locality:        locality,
	}, nil
}

// gatewayProxyConfig returns the bind rules of the gateway. It returns nil
// when the gateway uses the default bind rules.
func (c *cmd) gatewayProxyConfig(lanAddr, wanAddr api.ServiceAddress) (*api.AgentServiceConnectProxyConfig, error) {
	switch {
	case len(c.bindAddresses.value) > 0:
		// Bind only to the addresses that the user gives. Do not use the
		// default bind rules.
		return &api.AgentServiceConnectProxyConfig{
			Config: map[string]interface{}{
				"envoy_gateway_no_default_bind": true,
				"envoy_gateway_bind_addresses":  c.bindAddresses.value,
			},
		}, nil
	case canBind(lanAddr) && canBind(wanAddr):
		// The Envoy listeners bind to the tagged addresses when the gateway can
		// bind to the two addresses.
		return &api.AgentServiceConnectProxyConfig{
			Config: map[string]interface{}{
				"envoy_gateway_no_default_bind":       true,
				"envoy_gateway_bind_tagged_addresses": true,
			},
		}, nil
	case !canBind(lanAddr) && lanAddr.Address != "":
		return nil, fmt.Errorf("The LAN address %q will not be bindable. Either set a bindable address or override the bind addresses with -bind-address", lanAddr.Address) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	default:
		return nil, nil
	}
}

// gatewayCheck returns the TCP health check of the gateway, or nil for an API
// gateway.
func (c *cmd) gatewayCheck(lanAddr api.ServiceAddress) *api.AgentServiceCheck {
	// An API gateway has no default listener and no ready endpoint. A check
	// on its registration always fails.
	if c.gatewayKind == api.ServiceKindAPIGateway {
		return nil
	}

	tcpCheckAddr := lanAddr.Address
	if tcpCheckAddr == "" {
		// The gateway is in the same network namespace as the agent. So
		// the check can use the local host address.
		tcpCheckAddr = "127.0.0.1"
	}

	return &api.AgentServiceCheck{
		Name:                           fmt.Sprintf("%s listening", c.gatewayKind),
		TCP:                            ipaddr.FormatAddressPort(tcpCheckAddr, lanAddr.Port),
		Interval:                       "10s",
		DeregisterCriticalServiceAfter: c.deregAfterCritical,
	}
}

func (c *cmd) findBinary() (string, error) {
	if c.envoyBin != "" {
		return c.envoyBin, nil
	}
	return exec.LookPath("envoy")
}

func (c *cmd) templateArgs() (*BootstrapTplArgs, error) {
	httpCfg := api.DefaultConfig()
	c.http.MergeOntoConfig(httpCfg)

	// api.NewClient normalizes some values (Token, Scheme) on the Config.
	if _, err := api.NewClient(httpCfg); err != nil {
		return nil, err
	}

	xdsAddr, err := c.xdsAddress()
	if err != nil {
		return nil, err
	}

	c.warnDialFailure(xdsAddr)

	adminBindIP, adminPort, err := c.adminBindAddress()
	if err != nil {
		return nil, err
	}

	cluster, proxySourceService := c.proxyClusterNames()

	adminAccessLogPath := c.adminAccessLogPath
	if adminAccessLogPath == "" {
		adminAccessLogPath = DefaultAdminAccessLogPath
	}

	caPEM, err := c.agentCAPEM(xdsAddr, httpCfg)
	if err != nil {
		return nil, err
	}

	return &BootstrapTplArgs{
		GRPC:                  xdsAddr,
		ProxyCluster:          cluster,
		ProxyID:               c.proxyID,
		NodeName:              c.nodeName,
		ProxySourceService:    proxySourceService,
		AgentCAPEM:            caPEM,
		AdminAccessLogPath:    adminAccessLogPath,
		AdminBindAddress:      adminBindIP,
		AdminBindPort:         adminPort,
		Token:                 httpCfg.Token,
		LocalAgentClusterName: xds.LocalAgentClusterName,
		Namespace:             httpCfg.Namespace,
		Partition:             httpCfg.Partition,
		Datacenter:            httpCfg.Datacenter,
		PrometheusBackendPort: c.prometheusBackendPort,
		PrometheusScrapePath:  c.prometheusScrapePath,
		PrometheusCAFile:      c.prometheusCAFile,
		PrometheusCAPath:      c.prometheusCAPath,
		PrometheusCertFile:    c.prometheusCertFile,
		PrometheusKeyFile:     c.prometheusKeyFile,
	}, nil
}

// warnDialFailure dials the xDS address and writes a warning when the dial
// fails.
func (c *cmd) warnDialFailure(xdsAddr GRPC) {
	// The command can give the bootstrap to a different host (Nomad does
	// this). So do not dial the address for -bootstrap.
	if c.bootstrap {
		return
	}
	if err := checkDial(context.Background(), xdsAddr, c.dialer); err != nil {
		c.UI.Warn("There was an error dialing the xDS address: " + err.Error())
	}
}

// adminBindAddress returns the IP address and the port of the Envoy admin
// server.
func (c *cmd) adminBindAddress() (ip, port string, err error) {
	adminAddr, adminPort, err := net.SplitHostPort(c.adminBind)
	if err != nil {
		return "", "", fmt.Errorf("invalid OpenMiso HTTP address: %w", err)
	}

	// Envoy must bind to an IP address for a static address. So the command
	// resolves a DNS name or localhost here.
	adminBindIP, err := net.ResolveIPAddr("ip", adminAddr)
	if err != nil {
		return "", "", fmt.Errorf("Failed to resolve admin bind address: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return adminBindIP.String(), adminPort, nil
}

// proxyClusterNames returns the first values of the Envoy cluster name and of
// the source service name.
func (c *cmd) proxyClusterNames() (cluster, proxySourceService string) {
	// The cluster name is the service name when the command knows it. Here the
	// command can know the service name from the flags only. generateConfig
	// changes the cluster name later, from the proxy registration.
	cluster = c.proxyID
	switch {
	case c.sidecarFor != "":
		cluster = c.sidecarFor
		proxySourceService = c.sidecarFor
	case c.gateway != "" && c.gatewaySvcName != "":
		cluster = c.gatewaySvcName
		proxySourceService = c.gatewaySvcName
	}
	return cluster, proxySourceService
}

// agentCAPEM returns the CA certificates that Envoy uses to verify the agent.
// Each line break in the result is the two characters `\n`.
func (c *cmd) agentCAPEM(xdsAddr GRPC, httpCfg *api.Config) (string, error) {
	// Use the CA of the HTTP API when the user gives no gRPC CA.
	if xdsAddr.AgentTLS && c.grpcCAFile == "" {
		c.grpcCAFile = httpCfg.TLSConfig.CAFile
	}
	if xdsAddr.AgentTLS && c.grpcCAPath == "" {
		c.grpcCAPath = httpCfg.TLSConfig.CAPath
	}
	pems, err := tlsutil.LoadCAs(c.grpcCAFile, c.grpcCAPath)
	if err != nil {
		return "", err
	}
	caPEM := strings.ReplaceAll(strings.Join(pems, ""), "\n", "\\n")
	// Envoy does not start with an empty trusted CA. Without a CA it cannot
	// verify the certificate of the agent.
	if xdsAddr.AgentTLS && caPEM == "" {
		return "", errors.New("the gRPC connection to the agent uses TLS, but there is no CA to verify the agent: " +
			"set -grpc-ca-file or -grpc-ca-path")
	}
	return caPEM, nil
}

// proxyInfo holds the data from the proxy registration that the bootstrap
// needs.
type proxyInfo struct {
	config      *api.AgentServiceConnectProxyConfig
	serviceName string
	namespace   string
	partition   string
	datacenter  string
}

func (c *cmd) generateConfig() ([]byte, error) {
	args, err := c.templateArgs()
	if err != nil {
		return nil, err
	}
	c.logger.Debug("Generated template args")

	c.warnEmptyToken(args.Token)

	info, err := c.fetchProxyInfo()
	if err != nil {
		return nil, err
	}
	c.logger.Debug("Fetched registration info")
	if info.config == nil {
		return nil, errors.New("service is not a Connect proxy or gateway")
	}
	applyProxyInfo(args, &info)

	if err := generateAccessLogs(c, args); err != nil {
		return nil, err
	}
	c.logger.Debug("Generated access logs")

	var bsCfg BootstrapConfig
	bsCfg.ReadyBindAddr = c.readyBindAddr()

	if !c.disableCentralConfig {
		// Decode the bootstrap config from the proxy config.
		if err := mapstructure.WeakDecode(info.config.Config, &bsCfg); err != nil {
			return nil, fmt.Errorf("failed parsing Proxy.Config: %w", err)
		}
	}

	return bsCfg.GenerateJSON(args, c.omitDeprecatedTags)
}

// warnEmptyToken writes a warning when the ACL system is on and the token is
// empty.
func (c *cmd) warnEmptyToken(token string) {
	// Call an ACL endpoint. An ErrNotFound result tells that the ACL system is
	// on.
	_, _, err := c.client.ACL().TokenReadSelf(&api.QueryOptions{Token: token})
	if acl.IsErrNotFound(err) && token == "" {
		c.UI.Warn("No ACL token was provided to Envoy. Because the ACL system is enabled, pass a suitable ACL token for this service to Envoy to avoid potential communication failure.")
	}
}

// fetchProxyInfo gets the proxy registration from the local agent. When the
// -node-name flag is not empty, it gets the registration from the catalog.
func (c *cmd) fetchProxyInfo() (proxyInfo, error) {
	if c.nodeName != "" {
		return c.fetchProxyInfoFromCatalog()
	}
	svc, _, err := c.client.Agent().Service(c.proxyID, nil)
	if err != nil {
		return proxyInfo{}, fmt.Errorf("failed fetch proxy config from local agent: %w", err)
	}
	return proxyInfo{
		config:      svc.Proxy,
		serviceName: svc.Service,
		namespace:   svc.Namespace,
		partition:   svc.Partition,
		datacenter:  svc.Datacenter,
	}, nil
}

// fetchProxyInfoFromCatalog gets the proxy registration of the -node-name
// node from the catalog. It also sets the gateway kind from the registration.
func (c *cmd) fetchProxyInfoFromCatalog() (proxyInfo, error) {
	filter := fmt.Sprintf("ID == %q", c.proxyID)
	svcList, _, err := c.client.Catalog().NodeServiceList(c.nodeName,
		&api.QueryOptions{Filter: filter, MergeCentralConfig: true})
	if err != nil {
		return proxyInfo{}, fmt.Errorf("failed to fetch proxy config from catalog for node %q: %w", c.nodeName, err)
	}
	if len(svcList.Services) == 0 {
		return proxyInfo{}, fmt.Errorf("Proxy service with ID %q not found", c.proxyID) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if len(svcList.Services) > 1 {
		return proxyInfo{}, fmt.Errorf("Expected to find only one proxy service with ID %q, but more were found", c.proxyID) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}

	svc := svcList.Services[0]
	c.gatewayKind = svc.Kind
	return proxyInfo{
		config:      svc.Proxy,
		serviceName: svc.Service,
		namespace:   svc.Namespace,
		partition:   svc.Partition,
		datacenter:  svcList.Node.Datacenter,
	}, nil
}

// applyProxyInfo sets the template arguments from the proxy registration.
func applyProxyInfo(args *BootstrapTplArgs, info *proxyInfo) {
	if info.config.DestinationServiceName != "" {
		// Now the command knows the service name. Use it as the cluster name.
		args.ProxyCluster = info.config.DestinationServiceName
		args.ProxySourceService = info.config.DestinationServiceName
	} else {
		// Use the service name of the proxy registration as the source
		// service.
		args.ProxySourceService = info.serviceName
	}

	// Usually the HTTP client sets the namespace and the partition, so the
	// values are already correct. But the flags can be empty when the cluster
	// uses namespaces and partitions. The ACL token can also set them.
	// So set the values from the registration, and do not use "default"
	// for a different namespace or partition.
	if info.namespace != "" {
		args.Namespace = info.namespace
	}
	if info.partition != "" {
		args.Partition = info.partition
	}

	if info.datacenter != "" {
		// The value from the agent is always correct.
		args.Datacenter = info.datacenter
	}
}

// readyBindAddr returns the address of the ready listener, or an empty
// string for no ready listener.
func (c *cmd) readyBindAddr() string {
	var addr string
	// An ingress gateway gets a ready listener for its health check.
	if c.gatewayKind == api.ServiceKindIngressGateway {
		addr = c.lanAddress.String()
		// When the address flag is empty, the value is ":443" or a different
		// port with no host.
		if strings.HasPrefix(addr, ":") {
			addr = "127.0.0.1" + addr
		}
	}

	if c.envoyReadyBindAddress != "" && c.envoyReadyBindPort != 0 {
		addr = fmt.Sprintf("%s:%d", c.envoyReadyBindAddress, c.envoyReadyBindPort)
	}
	return addr
}

// generateAccessLogs gets the access log configuration from the global
// proxy-defaults entry. If there is a configuration, the function encodes it
// as JSON and adds it to the bootstrap template arguments.
func generateAccessLogs(c *cmd, args *BootstrapTplArgs) error {
	// Always use the default partition.
	configEntry, _, err := c.client.ConfigEntries().Get(api.ProxyDefaults, api.ProxyConfigGlobal, &api.QueryOptions{})

	// When there is no proxy-defaults entry, or when the server gives an
	// error, the function does not fail.
	var statusE api.StatusError
	if err != nil && !errors.As(err, &statusE) {
		return fmt.Errorf("failed fetch proxy-defaults: %w", err)
	}

	if configEntry == nil {
		return nil
	}

	proxyDefaults, ok := configEntry.(*api.ProxyConfigEntry)
	if !ok {
		return fmt.Errorf("config entry %s is not a valid proxy-default", configEntry.GetName())
	}

	if proxyDefaults.AccessLogs == nil {
		return nil
	}

	logConfigs, err := accessLogConfigs(proxyDefaults.AccessLogs)
	if err != nil {
		return err
	}
	args.AdminAccessLogConfig = logConfigs

	if c.adminAccessLogPath != DefaultAdminAccessLogPath {
		c.UI.Warn("-admin-access-log-path and proxy-defaults.accessLogs both specify Envoy access log configuration. Ignoring the deprecated -admin-access-log-path flag.")
	}
	return nil
}

// accessLogConfigs returns the Envoy access log configurations as JSON
// strings.
func accessLogConfigs(logs *api.AccessLogsConfig) ([]string, error) {
	accessLogsConfig := &structs.AccessLogsConfig{
		Enabled:             logs.Enabled,
		DisableListenerLogs: false,
		Type:                structs.LogSinkType(logs.Type),
		JSONFormat:          logs.JSONFormat,
		TextFormat:          logs.TextFormat,
		Path:                logs.Path,
	}
	envoyLoggers, err := accesslogs.MakeAccessLogs(accessLogsConfig, false)
	if err != nil {
		return nil, fmt.Errorf("failure generating Envoy access log configuration: %w", err)
	}

	// Encode each proto message as JSON.
	out := make([]string, 0, len(envoyLoggers))
	for _, msg := range envoyLoggers {
		logConfig, err := protojson.Marshal(msg)
		if err != nil {
			return nil, fmt.Errorf("could not marshal Envoy access log configuration: %w", err)
		}
		out = append(out, string(logConfig))
	}
	return out, nil
}

func (c *cmd) xdsAddress() (GRPC, error) {
	g := GRPC{}

	addr := c.grpcAddr
	if addr == "" {
		var err error
		addr, err = c.defaultXDSAddr()
		if err != nil {
			return g, err
		}
	}

	// The address can have the "https://" prefix in any case.
	if strings.HasPrefix(strings.ToLower(addr), "https://") {
		g.AgentTLS = true
	}

	// The address can be host:port with no scheme. The URL parser rejects an
	// IP host with no scheme ("first path segment in URL cannot contain
	// colon"). So the command does not parse the address as a URL. It also
	// accepts http(s)://host:port and unix:///path/to/file.
	socketPath := strings.TrimPrefix(addr, "unix://")
	if socketPath == addr {
		if err := resolveXDSHostPort(addr, &g); err != nil {
			return g, err
		}
		return g, nil
	}

	// The address is the path of a Unix socket.
	g.AgentSocket = socketPath
	// Encrypt the traffic on the Unix socket when the user sets a CA.
	if c.grpcCAFile != "" || c.grpcCAPath != "" {
		g.AgentTLS = true
	}
	return g, nil
}

// defaultXDSAddr returns the xDS address of the local agent when the
// -grpc-addr flag is empty.
func (c *cmd) defaultXDSAddr() (string, error) {
	// This lookup helps the user. It requires the ACL policy agent:read. A
	// sidecar can have no such permission.
	port, protocol, err := c.lookupXDSPort()
	// When the token has no agent:read permission, use the default values.
	// For a different error, gRPC is off or a fatal problem occurred.
	if err != nil && !strings.Contains(err.Error(), "Permission denied") {
		return "", fmt.Errorf("Error looking up xDS port: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	if port <= 0 {
		// This is the default port of dev mode. We also recommend this port
		// for all clusters.
		port = 8502
		c.UI.Warn("-grpc-addr not provided and unable to discover a gRPC address for xDS. Defaulting to localhost:8502")
	}
	return fmt.Sprintf("%vlocalhost:%v", protocol, port), nil
}

// resolveXDSHostPort sets the agent address and port of g from addr. addr is
// host:port, with an optional "http://" or "https://" prefix.
func resolveXDSHostPort(addr string, g *GRPC) error {
	hostPort := strings.TrimPrefix(addr, "http://")
	hostPort = strings.TrimPrefix(hostPort, "https://")

	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		return fmt.Errorf("invalid OpenMiso HTTP address: %w", err)
	}
	g.AgentPort = port

	// The agent cluster is STATIC, so the command must resolve DNS names such
	// as `localhost`. Envoy can resolve names with STRICT_DNS or LOGICAL_DNS.
	// But on macOS, Envoy resolves `localhost` to `[::]`, and Go resolves it
	// to an IPv4 address. Then Envoy cannot connect to a dev agent on
	// 127.0.0.1.
	agentIP, err := net.ResolveIPAddr("ip", host)
	if err != nil {
		return fmt.Errorf("Failed to resolve agent address: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	g.AgentAddress = agentIP.String()
	return nil
}

// lookupXDSPort gets the xDS port of the local agent. protocol is the scheme
// prefix of the address, or empty.
func (c *cmd) lookupXDSPort() (port int, protocol string, err error) {
	self, err := c.client.Agent().Self()
	if err != nil {
		return 0, "", err
	}

	type response struct {
		XDS struct {
			Ports struct {
				Plaintext int
				TLS       int
			}
		}
	}

	var resp response
	if decodeErr := mapstructure.Decode(self, &resp); decodeErr == nil {
		// Add this check when the code for 1.10 goes away:
		//
		// if resp.XDS.Ports.TLS <= 0 && resp.XDS.Ports.Plaintext <= 0 {
		// 	return 0, "", fmt.Errorf("agent has grpc disabled")
		// }
		if resp.XDS.Ports.TLS > 0 {
			return resp.XDS.Ports.TLS, "https://", nil
		}
		if resp.XDS.Ports.Plaintext > 0 {
			return resp.XDS.Ports.Plaintext, "http://", nil
		}
	}

	// Both ports are 0 when gRPC is off on the agent, or when the agent API
	// is old. For the two conditions, read the port from the DebugConfig.
	port, err = debugConfigGRPCPort(self)
	return port, "", err
}

// debugConfigGRPCPort reads the gRPC port from the DebugConfig of the agent.
// The agents of version 1.10 and earlier give the port only there. Remove
// this function in the next major version.
func debugConfigGRPCPort(self map[string]map[string]interface{}) (int, error) {
	cfg, ok := self["DebugConfig"]
	if !ok {
		return 0, errors.New("unexpected agent response: no debug config")
	}
	port, ok := cfg["GRPCPort"]
	if !ok {
		return 0, errors.New("agent does not have grpc port enabled")
	}
	portN, ok := port.(float64)
	if !ok {
		return 0, errors.New("invalid grpc port in agent response")
	}

	// This check is correct for all versions. But the code must use resp.XDS
	// when it is available.
	if portN < 0 {
		return 0, errors.New("agent has grpc disabled")
	}

	return int(portN), nil
}

// checkDial opens a test connection to the xDS address of g and closes it.
func checkDial(ctx context.Context, g GRPC, dialer contextDialer) error {
	var (
		conn net.Conn
		err  error
	)
	if g.AgentSocket != "" {
		conn, err = dialer.DialContext(ctx, "unix", g.AgentSocket)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", fmt.Sprintf("%s:%s", g.AgentAddress, g.AgentPort))
	}
	if err != nil {
		return err
	}
	if conn != nil {
		_ = conn.Close() //nolint:errcheck // the connection is a test only, and no data goes through it. semscope: allow(NASA-P10-07) the connection is a test only, and no data goes through it.
	}
	return nil
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Runs or Configures Envoy as a Connect proxy"
	help     = `
Usage: miso connect envoy [options] [-- pass-through options]

  Generates the bootstrap configuration needed to start an Envoy proxy instance
  for use as a Connect sidecar for a particular service instance. By default it
  will generate the config and then exec Envoy directly until it exits normally.

  It will search $PATH for the envoy binary but this can be overridden with
  -envoy-binary.

  It can instead only generate the bootstrap.json based on the current ENV and
  arguments using -bootstrap.

  The proxy requires service:write permissions for the service it represents.
  The token may be passed via the CLI or the MISO_HTTP_TOKEN environment
  variable.

  The example below shows how to start a local proxy as a sidecar to a "web"
  service instance. It assumes that the proxy was already registered with its
  Config for example via a sidecar_service block.

    $ miso connect envoy -sidecar-for web

  Additional arguments may be passed directly to Envoy by specifying a double
  dash followed by a list of options.

    $ miso connect envoy -sidecar-for web -- --log-level debug
`
)

type envoyCompat struct {
	isCompatible        bool
	versionIncompatible string
}

func checkEnvoyVersionCompatibility(envoyVersion string, unsupportedList []string) (envoyCompat, error) {
	v, err := version.NewVersion(envoyVersion)
	if err != nil {
		return envoyCompat{}, err
	}

	var ok bool

	// Make a constraint that rejects each unsupported version exactly.
	if len(unsupportedList) > 0 {
		ok, err = versionMatches(v, "!= "+strings.Join(unsupportedList, ", != "))
		if err != nil {
			return envoyCompat{}, err
		}
		if !ok {
			return envoyCompat{versionIncompatible: envoyVersion}, nil
		}
	}

	// Make a constraint from the bounds. The upper bound is the minor version
	// after the maximum, exclusive. So the constraint accepts all patches of
	// the maximum minor version.
	maxSupported, err := nextMinorVersion(xdscommon.GetMaxEnvoyMinorVersion())
	if err != nil {
		return envoyCompat{}, err
	}

	ok, err = versionMatches(v, fmt.Sprintf(">= %s, < %s", xdscommon.GetMinEnvoyMinorVersion(), maxSupported))
	if err != nil {
		return envoyCompat{}, err
	}
	if !ok {
		return envoyCompat{versionIncompatible: replacePatchVersionWithX(envoyVersion)}, nil
	}

	return envoyCompat{isCompatible: true}, nil
}

// versionMatches tells if v satisfies the constraint string.
func versionMatches(v *version.Version, constraint string) (bool, error) {
	constraints, err := version.NewConstraint(constraint)
	if err != nil {
		return false, err
	}
	return constraints.Check(v), nil
}

// nextMinorVersion returns the minor version after minorVersion. For
// "1.27" it returns "1.28".
func nextMinorVersion(minorVersion string) (string, error) {
	parts := strings.Split(minorVersion, ".")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid Envoy minor version %q", minorVersion)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s.%d", parts[0], minor+1), nil
}

// replacePatchVersionWithX replaces the patch number of v with "x". The
// result tells that the constraint is on the minor version, not on the
// patch.
func replacePatchVersionWithX(v string) string {
	a := strings.Split(v, ".")
	if len(a) < 2 {
		return v
	}
	return fmt.Sprintf("%s.%s.x", a[0], a[1])
}
