// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
)

// The kinds of config entries, and the fixed names of the global entries.
const (
	ServiceDefaults    string = "service-defaults"
	ProxyDefaults      string = "proxy-defaults"
	ServiceRouter      string = "service-router"
	ServiceSplitter    string = "service-splitter"
	ServiceResolver    string = "service-resolver"
	IngressGateway     string = "ingress-gateway"
	TerminatingGateway string = "terminating-gateway"
	ServiceIntentions  string = "service-intentions"
	MeshConfig         string = "mesh"
	ExportedServices   string = "exported-services"
	SamenessGroup      string = "sameness-group"
	RateLimitIPConfig  string = "control-plane-request-limit"

	ProxyConfigGlobal string = "global"
	MeshConfigMesh    string = "mesh"
	APIGateway        string = "api-gateway"
	TCPRoute          string = "tcp-route"
	InlineCertificate string = "inline-certificate"
	HTTPRoute         string = "http-route"
	JWTProvider       string = "jwt-provider"
)

// The names of the built-in Envoy extensions.
const (
	BuiltinAWSLambdaExtension        string = "builtin/aws/lambda"
	BuiltinExtAuthzExtension         string = "builtin/ext-authz"
	BuiltinLuaExtension              string = "builtin/lua"
	BuiltinPropertyOverrideExtension string = "builtin/property-override"
	BuiltinWasmExtension             string = "builtin/wasm"
	// BuiltinValidateExtension is not a valid extension type in a
	// configuration. Only the troubleshoot tools use it. It is here with the
	// other built-in extensions as a reference.
	BuiltinValidateExtension string = "builtin/proxy/validate"
)

// ConfigEntry is the interface of all the config entries.
type ConfigEntry interface {
	GetKind() string
	GetName() string
	GetPartition() string
	GetNamespace() string
	GetMeta() map[string]string
	GetCreateIndex() uint64
	GetModifyIndex() uint64
}

// MeshGatewayMode tells an upstream how to use the mesh gateways.
type MeshGatewayMode string

const (
	// MeshGatewayModeDefault is no mode. A different layer of the
	// configuration chain gives the mode.
	MeshGatewayModeDefault MeshGatewayMode = ""

	// MeshGatewayModeNone sends the upstream Connect connections directly,
	// not through a mesh gateway.
	MeshGatewayModeNone MeshGatewayMode = "none"

	// MeshGatewayModeLocal sends the upstream Connect connections to a mesh
	// gateway in the local datacenter.
	MeshGatewayModeLocal MeshGatewayMode = "local"

	// MeshGatewayModeRemote sends the upstream Connect connections to a mesh
	// gateway in a remote datacenter.
	MeshGatewayModeRemote MeshGatewayMode = "remote"
)

// MeshGatewayConfig controls how the upstream Connect services use the mesh
// gateways.
type MeshGatewayConfig struct {
	// Mode is the mode of the upstream connection.
	Mode MeshGatewayMode `json:",omitempty"`
}

// ProxyMode is the mode of a proxy.
type ProxyMode string

const (
	// ProxyModeDefault is no mode. A different layer of the configuration
	// chain gives the mode.
	ProxyModeDefault ProxyMode = ""

	// ProxyModeTransparent captures the inbound and outbound traffic of the
	// application and sends it through the proxy.
	ProxyModeTransparent ProxyMode = "transparent"

	// ProxyModeDirect makes the local application and the other proxies dial
	// the listeners of the proxy directly.
	ProxyModeDirect ProxyMode = "direct"
)

// TransparentProxyConfig holds the settings of the transparent proxy mode.
type TransparentProxyConfig struct {
	// OutboundListenerPort is the port of the listener that gets the
	// redirected outbound traffic of the application.
	OutboundListenerPort int `json:",omitempty" alias:"outbound_listener_port"`

	// DialedDirectly lets transparent proxies dial this proxy instance
	// directly. A direct dial does not use the discovery chain. Use it for
	// stateful services, for example a database cluster with a leader node.
	DialedDirectly bool `json:",omitempty" alias:"dialed_directly"`
}

// MutualTLSMode is the mTLS mode of the inbound traffic of a proxy.
type MutualTLSMode string

const (
	// MutualTLSModeDefault is no mode. A different layer of the configuration
	// chain gives the mode.
	MutualTLSModeDefault MutualTLSMode = ""

	// MutualTLSModeStrict requires mTLS for the inbound traffic.
	MutualTLSModeStrict MutualTLSMode = "strict"

	// MutualTLSModePermissive also accepts inbound traffic without mTLS.
	MutualTLSModePermissive MutualTLSMode = "permissive"
)

// ExposeConfig holds the HTTP paths that Envoy exposes outside of Connect.
// The user can expose some paths, all the HTTP and gRPC paths of the checks,
// or both.
type ExposeConfig struct {
	// Checks exposes all the HTTP and gRPC paths of the checks of the
	// service.
	Checks bool `json:",omitempty"`

	// Paths is the list of paths that the proxy exposes.
	Paths []ExposePath `json:",omitempty"`
}

// EnvoyExtension holds the configuration of an extension that changes Envoy
// resources.
type EnvoyExtension struct {
	Name         string
	Required     bool
	Arguments    map[string]interface{} `bexpr:"-"`
	MisoVersion  string
	EnvoyVersion string
}

// ExposePath is a path that the proxy exposes.
type ExposePath struct {
	// ListenerPort is the port of the proxy listener for the exposed paths.
	ListenerPort int `json:",omitempty" alias:"listener_port"`

	// Path is the path that the proxy exposes, for example "/metrics".
	Path string `json:",omitempty"`

	// LocalPathPort is the port on which the service listens for the path.
	LocalPathPort int `json:",omitempty" alias:"local_path_port"`

	// Protocol is the protocol of the upstream service: "http" or "http2".
	// The default is "http".
	Protocol string `json:",omitempty"`

	// ParsedFromCheck is true if the path comes from a registered check.
	ParsedFromCheck bool
}

// LogSinkType is the output of the access logs.
type LogSinkType string

// The outputs of the access logs.
const (
	DefaultLogSinkType LogSinkType = ""
	FileLogSinkType    LogSinkType = "file"
	StdErrLogSinkType  LogSinkType = "stderr"
	StdOutLogSinkType  LogSinkType = "stdout"
)

// AccessLogsConfig holds the default access log settings of all the Envoy
// instances in the datacenter or the partition.
type AccessLogsConfig struct {
	// Enabled turns on the access logs.
	Enabled bool `json:",omitempty" alias:"enabled"`

	// DisableListenerLogs turns off only the listener logs. Envoy writes
	// these logs for connections that it refuses because no listener filter
	// agrees with them.
	DisableListenerLogs bool `json:",omitempty" alias:"disable_listener_logs"`

	// Type is the output of the logs: "file", "stderr" or "stdout".
	Type LogSinkType `json:",omitempty" alias:"type"`

	// Path is the output file of the logs.
	Path string `json:",omitempty" alias:"path"`

	// JSONFormat and TextFormat give the log format. The format that has a
	// value gives the encoding of the log. Do not set both.
	JSONFormat string `json:",omitempty" alias:"json_format"`
	TextFormat string `json:",omitempty" alias:"text_format"`
}

// UpstreamConfiguration holds the upstream settings of a service.
type UpstreamConfiguration struct {
	// Overrides holds the settings of each upstream service. Each override
	// must have a name.
	Overrides []*UpstreamConfig `json:",omitempty"`

	// Defaults holds the default settings of all the upstreams of the
	// service. The name must be empty.
	Defaults *UpstreamConfig `json:",omitempty"`
}

// UpstreamConfig holds the settings of an upstream.
type UpstreamConfig struct {
	// Name has a value only in service-defaults.upstreamConfig.overrides.
	Name string `json:",omitempty"`

	// Partition has a value only in service-defaults.upstreamConfig.overrides.
	Partition string `json:",omitempty"`

	// Namespace has a value only in service-defaults.upstreamConfig.overrides.
	Namespace string `json:",omitempty"`

	// Peer has a value only in service-defaults.upstreamConfig.overrides.
	Peer string `json:",omitempty"`

	// EnvoyListenerJSON fully replaces the listener of the upstream (an
	// "escape hatch").
	//
	// Note: The escape hatch does not work with the discovery chain. When a
	// discovery chain is active, the proxy ignores it.
	EnvoyListenerJSON string `json:",omitempty" alias:"envoy_listener_json"`

	// EnvoyClusterJSON fully replaces the cluster of the upstream (an
	// "escape hatch"). The proxy adds the Connect client TLS certificate and
	// context, and they replace all the TLS settings.
	//
	// Note: The escape hatch does not work with the discovery chain. When a
	// discovery chain is active, the proxy ignores it.
	EnvoyClusterJSON string `json:",omitempty" alias:"envoy_cluster_json"`

	// Protocol is the protocol of the upstream service: "tcp", "http" or
	// "grpc". The proxy uses tcp for all other values. The protocol turns on
	// features such as metrics for each request, connection pools, traces
	// and routes.
	Protocol string `json:",omitempty"`

	// ConnectTimeoutMs is the timeout of a new connection to the upstream,
	// in milliseconds. The default is 5000 (5 seconds).
	ConnectTimeoutMs int `json:",omitempty" alias:"connect_timeout_ms"`

	// Limits are the limits that the proxy applies to the upstream of the
	// service instance.
	Limits *UpstreamLimits `json:",omitempty"`

	// PassiveHealthCheck controls how the proxy monitors the upstream
	// instances and removes them from the load balancer pool.
	PassiveHealthCheck *PassiveHealthCheck `json:",omitempty" alias:"passive_health_check"`

	// MeshGateway controls how the upstream uses the mesh gateways.
	MeshGateway MeshGatewayConfig `json:",omitempty" alias:"mesh_gateway" `

	// BalanceOutboundConnections tells the proxy to divide the outbound
	// connections equally across its worker threads. Only Envoy uses it.
	BalanceOutboundConnections string `json:",omitempty" alias:"balance_outbound_connections"`
}

// DestinationConfig is a virtual service: a service outside of Consul.
type DestinationConfig struct {
	// Addresses are the host names or IP addresses of the endpoint.
	Addresses []string `json:",omitempty"`

	// Port is the permitted port of the endpoint.
	Port int `json:",omitempty"`
}

// PassiveHealthCheck holds the settings of the outlier detection of Envoy.
type PassiveHealthCheck struct {
	// Interval is the time between two analyses of the hosts. Each analysis
	// can remove hosts from the pool or put hosts back in the pool.
	Interval time.Duration `json:",omitempty"`

	// MaxFailures is the number of failures in a row that removes a host
	// from the pool.
	MaxFailures uint32 `alias:"max_failures"`

	// EnforcingConsecutive5xx is the percent chance that Envoy removes a
	// host after a series of 5xx responses. Use it to stop the removals, or
	// to increase them slowly.
	EnforcingConsecutive5xx *uint32 `json:",omitempty" alias:"enforcing_consecutive_5xx"`

	// MaxEjectionPercent is the maximum percent of an upstream cluster that
	// the outlier detection can remove. The default is 10%. Envoy always
	// removes at least one host.
	MaxEjectionPercent *uint32 `json:",omitempty" alias:"max_ejection_percent"`

	// BaseEjectionTime is the base time that a host stays out of the pool.
	// The real time is the base time times the number of times that Envoy
	// removed the host, up to
	// max_ejection_time (default 300s). The default is 30000ms (30s).
	BaseEjectionTime *time.Duration `json:",omitempty" alias:"base_ejection_time"`
}

// UpstreamLimits holds the limits of an upstream of a service instance.
type UpstreamLimits struct {
	// MaxConnections is the maximum number of connections from the local
	// proxy to the upstream service.
	MaxConnections *int `alias:"max_connections"`

	// MaxPendingRequests is the maximum number of requests in the queue that
	// wait for a connection. It is mostly for HTTP/1.1 clusters, because
	// HTTP/2 sends all requests as streams over one connection.
	MaxPendingRequests *int `alias:"max_pending_requests"`

	// MaxConcurrentRequests is the maximum number of requests to the upstream
	// cluster at one time. It is mostly for HTTP/2 clusters, because
	// MaxConnections limits the HTTP/1.1 requests.
	MaxConcurrentRequests *int `alias:"max_concurrent_requests"`
}

// ServiceConfigEntry is the service-defaults config entry.
type ServiceConfigEntry struct {
	Kind                      string
	Name                      string
	Partition                 string                  `json:",omitempty"`
	Namespace                 string                  `json:",omitempty"`
	Protocol                  string                  `json:",omitempty"`
	Mode                      ProxyMode               `json:",omitempty"`
	TransparentProxy          *TransparentProxyConfig `json:",omitempty" alias:"transparent_proxy"`
	MutualTLSMode             MutualTLSMode           `json:",omitempty" alias:"mutual_tls_mode"`
	MeshGateway               MeshGatewayConfig       `json:",omitempty" alias:"mesh_gateway"`
	Expose                    ExposeConfig            `json:",omitempty"`
	ExternalSNI               string                  `json:",omitempty" alias:"external_sni"`
	UpstreamConfig            *UpstreamConfiguration  `json:",omitempty" alias:"upstream_config"`
	Destination               *DestinationConfig      `json:",omitempty"`
	MaxInboundConnections     int                     `json:",omitempty" alias:"max_inbound_connections"`
	LocalConnectTimeoutMs     int                     `json:",omitempty" alias:"local_connect_timeout_ms"`
	LocalRequestTimeoutMs     int                     `json:",omitempty" alias:"local_request_timeout_ms"`
	BalanceInboundConnections string                  `json:",omitempty" alias:"balance_inbound_connections"`
	EnvoyExtensions           []EnvoyExtension        `json:",omitempty" alias:"envoy_extensions"`
	Meta                      map[string]string       `json:",omitempty"`
	CreateIndex               uint64
	ModifyIndex               uint64
}

// GetKind implements ConfigEntry.
func (s *ServiceConfigEntry) GetKind() string { return s.Kind }

// GetName implements ConfigEntry.
func (s *ServiceConfigEntry) GetName() string { return s.Name }

// GetPartition implements ConfigEntry.
func (s *ServiceConfigEntry) GetPartition() string { return s.Partition }

// GetNamespace implements ConfigEntry.
func (s *ServiceConfigEntry) GetNamespace() string { return s.Namespace }

// GetMeta implements ConfigEntry.
func (s *ServiceConfigEntry) GetMeta() map[string]string { return s.Meta }

// GetCreateIndex implements ConfigEntry.
func (s *ServiceConfigEntry) GetCreateIndex() uint64 { return s.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (s *ServiceConfigEntry) GetModifyIndex() uint64 { return s.ModifyIndex }

// ProxyConfigEntry is the proxy-defaults config entry.
type ProxyConfigEntry struct {
	Kind                 string
	Name                 string
	Partition            string                               `json:",omitempty"`
	Namespace            string                               `json:",omitempty"`
	Mode                 ProxyMode                            `json:",omitempty"`
	TransparentProxy     *TransparentProxyConfig              `json:",omitempty" alias:"transparent_proxy"`
	MutualTLSMode        MutualTLSMode                        `json:",omitempty" alias:"mutual_tls_mode"`
	Config               map[string]interface{}               `json:",omitempty"`
	MeshGateway          MeshGatewayConfig                    `json:",omitempty" alias:"mesh_gateway"`
	Expose               ExposeConfig                         `json:",omitempty"`
	AccessLogs           *AccessLogsConfig                    `json:",omitempty" alias:"access_logs"`
	EnvoyExtensions      []EnvoyExtension                     `json:",omitempty" alias:"envoy_extensions"`
	FailoverPolicy       *ServiceResolverFailoverPolicy       `json:",omitempty" alias:"failover_policy"`
	PrioritizeByLocality *ServiceResolverPrioritizeByLocality `json:",omitempty" alias:"prioritize_by_locality"`

	Meta        map[string]string `json:",omitempty"`
	CreateIndex uint64
	ModifyIndex uint64
}

// GetKind implements ConfigEntry.
func (p *ProxyConfigEntry) GetKind() string { return p.Kind }

// GetName implements ConfigEntry. The name is always ProxyConfigGlobal.
func (p *ProxyConfigEntry) GetName() string { return ProxyConfigGlobal }

// GetPartition implements ConfigEntry.
func (p *ProxyConfigEntry) GetPartition() string { return p.Partition }

// GetNamespace implements ConfigEntry.
func (p *ProxyConfigEntry) GetNamespace() string { return p.Namespace }

// GetMeta implements ConfigEntry.
func (p *ProxyConfigEntry) GetMeta() map[string]string { return p.Meta }

// GetCreateIndex implements ConfigEntry.
func (p *ProxyConfigEntry) GetCreateIndex() uint64 { return p.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (p *ProxyConfigEntry) GetModifyIndex() uint64 { return p.ModifyIndex }

// makeConfigEntry returns an empty config entry of the kind kind with the
// name name.
func makeConfigEntry(kind, name string) (ConfigEntry, error) {
	switch kind {
	case ServiceDefaults:
		return &ServiceConfigEntry{Kind: kind, Name: name}, nil
	case ProxyDefaults:
		return &ProxyConfigEntry{Kind: kind, Name: name}, nil
	case ServiceRouter:
		return &ServiceRouterConfigEntry{Kind: kind, Name: name}, nil
	case ServiceSplitter:
		return &ServiceSplitterConfigEntry{Kind: kind, Name: name}, nil
	case ServiceResolver:
		return &ServiceResolverConfigEntry{Kind: kind, Name: name}, nil
	case IngressGateway:
		return &IngressGatewayConfigEntry{Kind: kind, Name: name}, nil
	case TerminatingGateway:
		return &TerminatingGatewayConfigEntry{Kind: kind, Name: name}, nil
	case ServiceIntentions:
		return &ServiceIntentionsConfigEntry{Kind: kind, Name: name}, nil
	case MeshConfig:
		return &MeshConfigEntry{}, nil
	case ExportedServices:
		return &ExportedServicesConfigEntry{Name: name}, nil
	case SamenessGroup:
		return &SamenessGroupConfigEntry{Kind: kind, Name: name}, nil
	case APIGateway:
		return &APIGatewayConfigEntry{Kind: kind, Name: name}, nil
	case TCPRoute:
		return &TCPRouteConfigEntry{Kind: kind, Name: name}, nil
	case InlineCertificate:
		return &InlineCertificateConfigEntry{Kind: kind, Name: name}, nil
	case HTTPRoute:
		return &HTTPRouteConfigEntry{Kind: kind, Name: name}, nil
	case RateLimitIPConfig:
		return &RateLimitIPConfigEntry{Kind: kind, Name: name}, nil
	case JWTProvider:
		return &JWTProviderConfigEntry{Kind: kind, Name: name}, nil
	default:
		return nil, fmt.Errorf("invalid config entry kind: %s", kind)
	}
}

// MakeConfigEntry returns an empty config entry of the kind kind with the
// name name.
func MakeConfigEntry(kind, name string) (ConfigEntry, error) {
	return makeConfigEntry(kind, name)
}

// DecodeConfigEntry decodes a config entry from a map that json.Unmarshal
// made.
//
// Limits:
//
//   - It does not work with a map from the HCL decoder. That map needs more
//     parse steps, because of the issues of map[string][]interface{}.
//   - It decodes only the camel case JSON names of the fields.
func DecodeConfigEntry(raw map[string]interface{}) (ConfigEntry, error) {
	kindVal, ok := raw["Kind"]
	if !ok {
		kindVal, ok = raw["kind"]
	}
	if !ok {
		return nil, errors.New("Payload does not contain a kind/Kind key at the top level") //nolint:staticcheck // ST1005: the text is the same as the agent decoder, and tests match it (ADR-0023).
	}

	kindStr, ok := kindVal.(string)
	if !ok {
		return nil, errors.New("Kind value in payload is not a string") //nolint:staticcheck // ST1005: the text is the same as the agent decoder, and tests match it (ADR-0023).
	}
	entry, err := makeConfigEntry(kindStr, "")
	if err != nil {
		return nil, err
	}

	decodeConf := &mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToTimeHookFunc(time.RFC3339),
		),
		Result:           &entry,
		WeaklyTypedInput: true,
	}

	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return nil, err
	}

	return entry, decoder.Decode(raw)
}

// DecodeConfigEntryFromJSON decodes a config entry from JSON data.
func DecodeConfigEntryFromJSON(data []byte) (ConfigEntry, error) {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	return DecodeConfigEntry(raw)
}

// decodeConfigEntrySlice decodes each map of raw as a config entry.
func decodeConfigEntrySlice(raw []map[string]interface{}) ([]ConfigEntry, error) {
	var entries []ConfigEntry
	for _, rawEntry := range raw {
		entry, err := DecodeConfigEntry(rawEntry)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// ConfigEntries gives access to the config entry endpoints.
type ConfigEntries struct {
	c *Client
}

// ConfigEntries returns a handle to the config entry endpoints.
func (c *Client) ConfigEntries() *ConfigEntries {
	return &ConfigEntries{c}
}

// Get returns the config entry of the kind kind with the name name.
func (conf *ConfigEntries) Get(kind, name string, q *QueryOptions) (ConfigEntry, *QueryMeta, error) {
	if kind == "" || name == "" {
		return nil, nil, errors.New("both kind and name parameters must not be empty")
	}

	entry, err := makeConfigEntry(kind, name)
	if err != nil {
		return nil, nil, err
	}

	r := conf.c.newRequest(http.MethodGet, fmt.Sprintf("/v1/config/%s/%s", kind, name))
	r.setQueryOptions(q)
	rtt, resp, err := conf.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	if err := decodeBody(resp, entry); err != nil {
		return nil, nil, err
	}

	return entry, qm, nil
}

// List returns all the config entries of the kind kind.
func (conf *ConfigEntries) List(kind string, q *QueryOptions) ([]ConfigEntry, *QueryMeta, error) {
	if kind == "" {
		return nil, nil, errors.New("the kind parameter must not be empty")
	}

	r := conf.c.newRequest(http.MethodGet, "/v1/config/"+kind)
	r.setQueryOptions(q)
	rtt, resp, err := conf.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}
	defer closeResponseBody(resp)
	err = requireOK(resp)
	if err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	var raw []map[string]interface{}
	err = decodeBody(resp, &raw)
	if err != nil {
		return nil, nil, err
	}

	entries, err := decodeConfigEntrySlice(raw)
	if err != nil {
		return nil, nil, err
	}

	return entries, qm, nil
}

// Set writes the config entry. It returns true if the server wrote it.
func (conf *ConfigEntries) Set(entry ConfigEntry, w *WriteOptions) (bool, *WriteMeta, error) {
	return conf.set(entry, nil, w)
}

// CAS writes the config entry only if its ModifyIndex is index. It returns
// true if the server wrote it.
func (conf *ConfigEntries) CAS(entry ConfigEntry, index uint64, w *WriteOptions) (bool, *WriteMeta, error) {
	return conf.set(entry, map[string]string{string(KVCAS): strconv.FormatUint(index, 10)}, w)
}

// set writes the config entry with the query parameters params.
func (conf *ConfigEntries) set(entry ConfigEntry, params map[string]string, w *WriteOptions) (bool, *WriteMeta, error) {
	r := conf.c.newRequest(http.MethodPut, "/v1/config")
	r.setWriteOptions(w)
	for param, value := range params {
		r.params.Set(param, value)
	}
	r.obj = entry
	return conf.doBoolRequest(r)
}

// Delete deletes the config entry of the kind kind with the name name.
func (conf *ConfigEntries) Delete(kind, name string, w *WriteOptions) (*WriteMeta, error) {
	_, wm, err := conf.delete(kind, name, nil, w)
	return wm, err
}

// DeleteCAS deletes the config entry only if its ModifyIndex is index. It
// returns true if the delete succeeded. If another process changed the entry,
// the index is different, and DeleteCAS returns false.
func (conf *ConfigEntries) DeleteCAS(kind, name string, index uint64, w *WriteOptions) (bool, *WriteMeta, error) {
	return conf.delete(kind, name, map[string]string{string(KVCAS): strconv.FormatUint(index, 10)}, w)
}

// delete deletes the config entry with the query parameters params.
func (conf *ConfigEntries) delete(kind, name string, params map[string]string, w *WriteOptions) (bool, *WriteMeta, error) {
	if kind == "" || name == "" {
		return false, nil, errors.New("both kind and name parameters must not be empty")
	}

	r := conf.c.newRequest(http.MethodDelete, fmt.Sprintf("/v1/config/%s/%s", kind, name))
	r.setWriteOptions(w)
	for param, value := range params {
		r.params.Set(param, value)
	}
	return conf.doBoolRequest(r)
}

// doBoolRequest sends r and returns true if the response body has "true".
func (conf *ConfigEntries) doBoolRequest(r *request) (bool, *WriteMeta, error) {
	rtt, resp, err := conf.c.doRequest(r)
	if err != nil {
		return false, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return false, nil, err
	}

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, resp.Body); err != nil {
		return false, nil, fmt.Errorf("Failed to read response: %w", err) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}
	res := strings.Contains(buf.String(), "true")

	wm := &WriteMeta{RequestTime: rtt}
	return res, wm, nil
}
