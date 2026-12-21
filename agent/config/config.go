// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/infrashift/openmiso/internal/cueconfig"
)

// The formats of a FileSource. CUE also reads JSON, so both formats use the
// same reader. The format of a file comes from the extension of its name.
const (
	FormatCUE  = "cue"
	FormatJSON = "json"
)

// Source parses configuration from some source.
type Source interface {
	// Source returns an identifier for the Source that can be used in error message
	Source() string
	// Parse a configuration and return the result.
	Parse() (Config, error)
}

// ErrNoData indicates to Builder.Build that the source contained no data, and
// it can be skipped.
var ErrNoData = fmt.Errorf("config source contained no data")

// FileSource implements Source and parses a config from a file. Format is
// FormatCUE or FormatJSON.
type FileSource struct {
	Name   string
	Format string
	Data   string
}

func (f FileSource) Source() string {
	return f.Name
}

// Parse a config file in CUE or JSON format.
func (f FileSource) Parse() (Config, error) {
	return UnifiedSource{Name: f.Name, Sources: []FileSource{f}}.Parse()
}

// UnifiedSource implements Source. It unifies the CUE or JSON text of each
// of its Sources (ADR-0008). Two sources that give different values to one
// field are a conflict. No source overrides another.
type UnifiedSource struct {
	Name    string
	Sources []FileSource
	// Tags set the fields with a @tag attribute. Each tag has the form
	// key=value.
	Tags []string
}

// Source returns the name of the unified source.
func (u UnifiedSource) Source() string {
	return u.Name
}

// Parse unifies the sources. Then CUE decodes the result directly into a
// Config (ADR-0035). An error gives the file and the position of the value.
func (u UnifiedSource) Parse() (Config, error) {
	texts, err := u.texts()
	if err != nil {
		return Config{}, err
	}
	v, err := cueconfig.Unify(u.Name, texts, u.Tags)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := cueconfig.Decode(u.Name, v, &c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Text returns the unified sources as CUE text.
func (u UnifiedSource) Text() (string, error) {
	texts, err := u.texts()
	if errors.Is(err, ErrNoData) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return cueconfig.UnifyText(u.Name, texts, u.Tags)
}

// texts returns the sources with data. With no such source, it returns
// ErrNoData, or an error when there are tags.
func (u UnifiedSource) texts() ([]cueconfig.Text, error) {
	texts := make([]cueconfig.Text, 0, len(u.Sources))
	for _, f := range u.Sources {
		if f.Data == "" {
			continue
		}
		if f.Format != FormatCUE && f.Format != FormatJSON {
			return nil, fmt.Errorf("%s: invalid format: %s", f.Name, f.Format)
		}
		texts = append(texts, cueconfig.Text{Name: f.Name, Data: f.Data})
	}
	switch {
	case len(texts) > 0:
		return texts, nil
	case len(u.Tags) > 0:
		return nil, fmt.Errorf("%d tags, but no configuration file declares a tag", len(u.Tags))
	default:
		return nil, ErrNoData
	}
}

// LiteralSource implements Source and returns an existing Config struct.
type LiteralSource struct {
	Name   string
	Config Config
}

func (l LiteralSource) Source() string {
	return l.Name
}

// Parse returns the Config of the source.
func (l LiteralSource) Parse() (Config, error) { //nolint:gocritic // hugeParam: the callers use LiteralSource as a value.
	return l.Config, nil
}

// Cache configuration for the agent/cache.
type Cache struct {
	// EntryFetchMaxBurst max burst size of RateLimit for a single cache entry
	EntryFetchMaxBurst *int `json:"entry_fetch_max_burst"`
	// EntryFetchRate represents the max calls/sec for a single cache entry
	EntryFetchRate *float64 `json:"entry_fetch_rate"`
}

// Config defines the format of a configuration file in CUE or JSON
// format.
//
// CUE decodes a file directly into this struct (ADR-0035). The json tag of a
// field is its key. A file must use the key with the same case, and a key that
// no field has is an error. The agent does not write this struct as JSON.
//
// It must contain only pointer values, slices and maps to support
// standardized merging of multiple Config structs into one.
//
// Since this is the format which users use to specify their
// configuration it should be treated as an external API which cannot be
// changed and refactored at will since this will break existing setups.
type Config struct {
	// Secrets holds the secrets that the agent gets from auto-config. No
	// configuration file can set them (ADR-0008).
	Secrets Secrets `json:"-"`

	ACL                              ACL                          `json:"acl"`
	Addresses                        Addresses                    `json:"addresses"`
	AdvertiseAddrLAN                 *string                      `json:"advertise_addr"`
	AdvertiseAddrLANIPv4             *string                      `json:"advertise_addr_ipv4"`
	AdvertiseAddrLANIPv6             *string                      `json:"advertise_addr_ipv6"`
	AdvertiseAddrWAN                 *string                      `json:"advertise_addr_wan"`
	AdvertiseAddrWANIPv4             *string                      `json:"advertise_addr_wan_ipv4"`
	AdvertiseAddrWANIPv6             *string                      `json:"advertise_addr_wan_ipv6"`
	AdvertiseReconnectTimeout        *string                      `json:"advertise_reconnect_timeout"`
	AutoConfig                       AutoConfigRaw                `json:"auto_config"`
	Autopilot                        Autopilot                    `json:"autopilot"`
	BindAddr                         *string                      `json:"bind_addr"`
	Bootstrap                        *bool                        `json:"bootstrap"`
	BootstrapExpect                  *int                         `json:"bootstrap_expect"`
	Cache                            Cache                        `json:"cache"`
	CheckOutputMaxSize               *int                         `json:"check_output_max_size"`
	CheckUpdateInterval              *string                      `json:"check_update_interval"`
	Checks                           map[string]CheckDefinition   `json:"checks"`
	ClientAddr                       *string                      `json:"client_addr"`
	ConfigEntries                    ConfigEntries                `json:"config_entries"`
	AutoEncrypt                      AutoEncrypt                  `json:"auto_encrypt"`
	Connect                          Connect                      `json:"connect"`
	DNS                              DNS                          `json:"dns_config"`
	DNSDomain                        *string                      `json:"domain"`
	DNSAltDomain                     *string                      `json:"alt_domain"`
	DNSRecursors                     []string                     `json:"recursors"`
	DataDir                          *string                      `json:"data_dir"`
	Datacenter                       *string                      `json:"datacenter"`
	DefaultQueryTime                 *string                      `json:"default_query_time"`
	DisableCoordinates               *bool                        `json:"disable_coordinates"`
	DisableHostNodeID                *bool                        `json:"disable_host_node_id"`
	DisableHTTPUnprintableCharFilter *bool                        `json:"disable_http_unprintable_char_filter"`
	DisableKeyringFile               *bool                        `json:"disable_keyring_file"`
	DisableRemoteExec                *bool                        `json:"disable_remote_exec"`
	DiscardCheckOutput               *bool                        `json:"discard_check_output"`
	DiscoveryMaxStale                *string                      `json:"discovery_max_stale"`
	EnableAgentTLSForChecks          *bool                        `json:"enable_agent_tls_for_checks"`
	EnableCentralServiceConfig       *bool                        `json:"enable_central_service_config"`
	EnableDebug                      *bool                        `json:"enable_debug"`
	EnableScriptChecks               *bool                        `json:"enable_script_checks"`
	EnableLocalScriptChecks          *bool                        `json:"enable_local_script_checks"`
	EnableSyslog                     *bool                        `json:"enable_syslog"`
	EncryptKeyFile                   *string                      `json:"encrypt_file"`
	EncryptVerifyIncoming            *bool                        `json:"encrypt_verify_incoming"`
	EncryptVerifyOutgoing            *bool                        `json:"encrypt_verify_outgoing"`
	GossipLAN                        GossipLANConfig              `json:"gossip_lan"`
	GossipWAN                        GossipWANConfig              `json:"gossip_wan"`
	HTTPConfig                       HTTPConfig                   `json:"http_config"`
	LeaveOnTerm                      *bool                        `json:"leave_on_terminate"`
	LicensePath                      *string                      `json:"license_path"`
	Limits                           Limits                       `json:"limits"`
	Locality                         *Locality                    `json:"locality"`
	LogJSON                          *bool                        `json:"log_json"`
	LogFile                          *string                      `json:"log_file"`
	LogRotateDuration                *string                      `json:"log_rotate_duration"`
	LogRotateBytes                   *int                         `json:"log_rotate_bytes"`
	LogRotateMaxFiles                *int                         `json:"log_rotate_max_files"`
	MaxQueryTime                     *string                      `json:"max_query_time"`
	NodeID                           *string                      `json:"node_id"`
	NodeMeta                         map[string]string            `json:"node_meta"`
	NodeName                         *string                      `json:"node_name"`
	Peering                          Peering                      `json:"peering"`
	Performance                      Performance                  `json:"performance"`
	PidFile                          *string                      `json:"pid_file"`
	Ports                            Ports                        `json:"ports"`
	PrimaryDatacenter                *string                      `json:"primary_datacenter"`
	PrimaryGateways                  []string                     `json:"primary_gateways"`
	PrimaryGatewaysInterval          *string                      `json:"primary_gateways_interval"`
	RPCProtocol                      *int                         `json:"protocol"`
	RaftProtocol                     *int                         `json:"raft_protocol"`
	RaftSnapshotThreshold            *int                         `json:"raft_snapshot_threshold"`
	RaftSnapshotInterval             *string                      `json:"raft_snapshot_interval"`
	RaftTrailingLogs                 *int                         `json:"raft_trailing_logs"`
	ReconnectTimeoutLAN              *string                      `json:"reconnect_timeout"`
	ReconnectTimeoutWAN              *string                      `json:"reconnect_timeout_wan"`
	RejoinAfterLeave                 *bool                        `json:"rejoin_after_leave"`
	AutoReloadConfig                 *bool                        `json:"auto_reload_config"`
	RetryJoinIntervalLAN             *string                      `json:"retry_interval"`
	RetryJoinIntervalWAN             *string                      `json:"retry_interval_wan"`
	RetryJoinLAN                     []string                     `json:"retry_join"`
	RetryJoinMaxAttemptsLAN          *int                         `json:"retry_max"`
	RetryJoinMaxAttemptsWAN          *int                         `json:"retry_max_wan"`
	RetryJoinWAN                     []string                     `json:"retry_join_wan"`
	SerfAllowedCIDRsLAN              []string                     `json:"serf_lan_allowed_cidrs"`
	SerfAllowedCIDRsWAN              []string                     `json:"serf_wan_allowed_cidrs"`
	SerfBindAddrLAN                  *string                      `json:"serf_lan"`
	SerfBindAddrWAN                  *string                      `json:"serf_wan"`
	ServerMode                       *bool                        `json:"server"`
	ServerName                       *string                      `json:"server_name"`
	ServerRejoinAgeMax               *string                      `json:"server_rejoin_age_max"`
	Services                         map[string]ServiceDefinition `json:"services"`
	SessionTTLMin                    *string                      `json:"session_ttl_min"`
	SkipLeaveOnInt                   *bool                        `json:"skip_leave_on_interrupt"`
	SyslogFacility                   *string                      `json:"syslog_facility"`
	TLS                              TLS                          `json:"tls"`
	TaggedAddresses                  map[string]string            `json:"tagged_addresses"`
	Telemetry                        Telemetry                    `json:"telemetry"`
	TranslateWANAddrs                *bool                        `json:"translate_wan_addrs"`
	XDS                              XDS                          `json:"xds"`

	UnixSocket UnixSocket               `json:"unix_sockets"`
	Watches    []map[string]interface{} `json:"watches"`

	RPC RPC `json:"rpc"`

	RaftLogStore RaftLogStoreRaw `json:"raft_logstore"`

	// UseStreamingBackend instead of blocking queries for service health and
	// any other endpoints which support streaming.
	UseStreamingBackend *bool `json:"use_streaming_backend"`

	// This isn't used by Consul but we've documented a feature where users
	// can deploy their snapshot agent configs alongside their Consul configs
	// so we have a placeholder here so it can be parsed but this doesn't
	// manifest itself in any way inside the runtime config.
	SnapshotAgent map[string]interface{} `json:"snapshot_agent"`

	// non-user configurable values
	AEInterval                 *string    `json:"ae_interval"`
	CheckDeregisterIntervalMin *string    `json:"check_deregister_interval_min"`
	CheckReapInterval          *string    `json:"check_reap_interval"`
	Consul                     Consul     `json:"consul"`
	Revision                   *string    `json:"revision"`
	SegmentLimit               *int       `json:"segment_limit"`
	SegmentNameLimit           *int       `json:"segment_name_limit"`
	SyncCoordinateIntervalMin  *string    `json:"sync_coordinate_interval_min"`
	SyncCoordinateRateTarget   *float64   `json:"sync_coordinate_rate_target"`
	Version                    *string    `json:"version"`
	VersionPrerelease          *string    `json:"version_prerelease"`
	VersionMetadata            *string    `json:"version_metadata"`
	BuildDate                  *time.Time `json:"build_date"`

	// Enterprise Only
	Audit Audit `json:"audit"`
	// Enterprise Only
	ReadReplica *bool `json:"read_replica"`
	// Enterprise Only
	SegmentName *string `json:"segment"`
	// Enterprise Only
	Segments []Segment `json:"segments"`
	// Enterprise Only
	Partition *string `json:"partition"`

	// Enterprise Only - not user configurable
	LicensePollBaseTime   *string `json:"license_poll_base_time"`
	LicensePollMaxTime    *string `json:"license_poll_max_time"`
	LicenseUpdateBaseTime *string `json:"license_update_base_time"`
	LicenseUpdateMaxTime  *string `json:"license_update_max_time"`

	// license reporting
	Reporting Reporting `json:"reporting"`
}

type GossipLANConfig struct {
	GossipNodes    *int    `json:"gossip_nodes"`
	GossipInterval *string `json:"gossip_interval"`
	ProbeInterval  *string `json:"probe_interval"`
	ProbeTimeout   *string `json:"probe_timeout"`
	SuspicionMult  *int    `json:"suspicion_mult"`
	RetransmitMult *int    `json:"retransmit_mult"`
}

type GossipWANConfig struct {
	GossipNodes    *int    `json:"gossip_nodes"`
	GossipInterval *string `json:"gossip_interval"`
	ProbeInterval  *string `json:"probe_interval"`
	ProbeTimeout   *string `json:"probe_timeout"`
	SuspicionMult  *int    `json:"suspicion_mult"`
	RetransmitMult *int    `json:"retransmit_mult"`
}

// Locality identifies where a given entity is running.
type Locality struct {
	// Region is region the zone belongs to.
	Region *string `json:"region"`

	// Zone is the zone the entity is running in.
	Zone *string `json:"zone"`
}

type Consul struct {
	Coordinate struct {
		UpdateBatchSize  *int    `json:"update_batch_size"`
		UpdateMaxBatches *int    `json:"update_max_batches"`
		UpdatePeriod     *string `json:"update_period"`
	} `json:"coordinate"`

	Raft struct {
		ElectionTimeout    *string `json:"election_timeout"`
		HeartbeatTimeout   *string `json:"heartbeat_timeout"`
		LeaderLeaseTimeout *string `json:"leader_lease_timeout"`
	} `json:"raft"`

	Server struct {
		HealthInterval *string `json:"health_interval"`
	} `json:"server"`
}

type Addresses struct {
	DNS     *string `json:"dns"`
	HTTP    *string `json:"http"`
	HTTPS   *string `json:"https"`
	GRPC    *string `json:"grpc"`
	GRPCTLS *string `json:"grpc_tls"`
}

type AdvertiseAddrsConfig struct {
	RPC     *string `json:"rpc"`
	SerfLAN *string `json:"serf_lan"`
	SerfWAN *string `json:"serf_wan"`
}

type Autopilot struct {
	CleanupDeadServers      *bool   `json:"cleanup_dead_servers"`
	LastContactThreshold    *string `json:"last_contact_threshold"`
	MaxTrailingLogs         *int    `json:"max_trailing_logs"`
	MinQuorum               *uint   `json:"min_quorum"`
	ServerStabilizationTime *string `json:"server_stabilization_time"`
}

// ServiceWeights defines the registration of weights used in DNS for a Service
type ServiceWeights struct {
	Passing *int `json:"passing"`
	Warning *int `json:"warning"`
}

type ServiceAddress struct {
	Address *string `json:"address"`
	Port    *int    `json:"port"`
}

type ServiceDefinition struct {
	Kind              *string                   `json:"kind"`
	ID                *string                   `json:"id"`
	Name              *string                   `json:"name"`
	Tags              []string                  `json:"tags"`
	Address           *string                   `json:"address"`
	TaggedAddresses   map[string]ServiceAddress `json:"tagged_addresses"`
	Meta              map[string]string         `json:"meta"`
	Port              *int                      `json:"port"`
	SocketPath        *string                   `json:"socket_path"`
	Check             *CheckDefinition          `json:"check"`
	Checks            []CheckDefinition         `json:"checks"`
	TokenFile         *string                   `json:"token_file"`
	Weights           *ServiceWeights           `json:"weights"`
	EnableTagOverride *bool                     `json:"enable_tag_override"`
	Proxy             *ServiceProxy             `json:"proxy"`
	Connect           *ServiceConnect           `json:"connect"`

	EnterpriseMeta
}

type CheckDefinition struct {
	ID                             *string             `json:"id"`
	Name                           *string             `json:"name"`
	Notes                          *string             `json:"notes"`
	ServiceID                      *string             `json:"service_id"`
	TokenFile                      *string             `json:"token_file"`
	Status                         *string             `json:"status"`
	ScriptArgs                     []string            `json:"args"`
	HTTP                           *string             `json:"http"`
	Header                         map[string][]string `json:"header"`
	Method                         *string             `json:"method"`
	Body                           *string             `json:"body"`
	DisableRedirects               *bool               `json:"disable_redirects"`
	OutputMaxSize                  *int                `json:"output_max_size"`
	TCP                            *string             `json:"tcp"`
	TCPUseTLS                      *bool               `json:"tcp_use_tls"`
	UDP                            *string             `json:"udp"`
	Interval                       *string             `json:"interval"`
	DockerContainerID              *string             `json:"docker_container_id"`
	Shell                          *string             `json:"shell"`
	GRPC                           *string             `json:"grpc"`
	GRPCUseTLS                     *bool               `json:"grpc_use_tls"`
	TLSServerName                  *string             `json:"tls_server_name"`
	TLSSkipVerify                  *bool               `json:"tls_skip_verify"`
	AliasNode                      *string             `json:"alias_node"`
	AliasService                   *string             `json:"alias_service"`
	Timeout                        *string             `json:"timeout"`
	TTL                            *string             `json:"ttl"`
	H2PING                         *string             `json:"h2ping"`
	H2PingUseTLS                   *bool               `json:"h2ping_use_tls"`
	OSService                      *string             `json:"os_service"`
	SuccessBeforePassing           *int                `json:"success_before_passing"`
	FailuresBeforeWarning          *int                `json:"failures_before_warning"`
	FailuresBeforeCritical         *int                `json:"failures_before_critical"`
	DeregisterCriticalServiceAfter *string             `json:"deregister_critical_service_after"`

	EnterpriseMeta
}

// ServiceConnect is the connect block within a service registration
type ServiceConnect struct {
	// Native is true when this service can natively understand Connect.
	Native *bool `json:"native"`

	// SidecarService is a nested Service Definition to register at the same time.
	// It's purely a convenience mechanism to allow specifying a sidecar service
	// along with the application service definition. It's nested nature allows
	// all of the fields to be defaulted which can reduce the amount of
	// boilerplate needed to register a sidecar service separately, but the end
	// result is identical to just making a second service registration via any
	// other means.
	SidecarService *ServiceDefinition `json:"sidecar_service"`
}

// ServiceProxy is the additional config needed for a Kind = connect-proxy
// registration.
type ServiceProxy struct {
	// DestinationServiceName is required and is the name of the service to accept
	// traffic for.
	DestinationServiceName *string `json:"destination_service_name"`

	// DestinationServiceID is optional and should only be specified for
	// "side-car" style proxies where the proxy is in front of just a single
	// instance of the service. It should be set to the service ID of the instance
	// being represented which must be registered to the same agent. It's valid to
	// provide a service ID that does not yet exist to avoid timing issues when
	// bootstrapping a service with a proxy.
	DestinationServiceID *string `json:"destination_service_id"`

	// LocalServiceAddress is the address of the local service instance. It is
	// optional and should only be specified for "side-car" style proxies. It will
	// default to 127.0.0.1 if the proxy is a "side-car" (DestinationServiceID is
	// set) but otherwise will be ignored.
	LocalServiceAddress *string `json:"local_service_address"`

	// LocalServicePort is the port of the local service instance. It is optional
	// and should only be specified for "side-car" style proxies. It will default
	// to the registered port for the instance if the proxy is a "side-car"
	// (DestinationServiceID is set) but otherwise will be ignored.
	LocalServicePort *int `json:"local_service_port"`

	// LocalServiceSocketPath is the socket of the local service instance. It is optional
	// and should only be specified for "side-car" style proxies.
	LocalServiceSocketPath string `json:"local_service_socket_path"`

	// TransparentProxy configuration.
	TransparentProxy *TransparentProxyConfig `json:"transparent_proxy"`

	// Mode represents how the proxy's inbound and upstream listeners are dialed.
	Mode *string `json:"mode"`

	// Config is the arbitrary configuration data provided with the proxy
	// registration.
	Config map[string]interface{} `json:"config"`

	// Upstreams describes any upstream dependencies the proxy instance should
	// setup.
	Upstreams []Upstream `json:"upstreams"`

	// Mesh Gateway Configuration
	MeshGateway *MeshGatewayConfig `json:"mesh_gateway"`

	// Expose defines whether checks or paths are exposed through the proxy
	Expose *ExposeConfig `json:"expose"`
}

// Upstream represents a single upstream dependency for a service or proxy. It
// describes the mechanism used to discover instances to communicate with (the
// Target) as well as any potential client configuration that may be useful such
// as load balancer options, timeouts etc.
type Upstream struct {
	// Destination fields are the required ones for determining what this upstream
	// points to. Depending on DestinationType some other fields below might
	// further restrict the set of instances allowable.
	//
	// DestinationType would be better as an int constant but even with custom
	// JSON marshallers it causes havoc with all the mapstructure mangling we do
	// on service definitions in various places.
	DestinationType      *string `json:"destination_type"`
	DestinationNamespace *string `json:"destination_namespace"`
	DestinationPartition *string `json:"destination_partition"`
	DestinationPeer      *string `json:"destination_peer"`
	DestinationName      *string `json:"destination_name"`

	// Datacenter that the service discovery request should be run against. Note
	// for prepared queries, the actual results might be from a different
	// datacenter.
	Datacenter *string `json:"datacenter"`

	// It would be worth thinking about a separate structure for these four items,
	// unifying under address as something like "unix:/tmp/foo", "tcp:localhost:80" could make sense
	// LocalBindAddress is the ip address a side-car proxy should listen on for
	// traffic destined for this upstream service. Default if empty and local bind socket
	// is not present is 127.0.0.1.
	LocalBindAddress *string `json:"local_bind_address"`

	// LocalBindPort is the ip address a side-car proxy should listen on for traffic
	// destined for this upstream service. Required.
	LocalBindPort *int `json:"local_bind_port"`

	// These are exclusive with LocalBindAddress/LocalBindPort. These are created under our control.
	LocalBindSocketPath *string `json:"local_bind_socket_path"`
	LocalBindSocketMode *string `json:"local_bind_socket_mode"`

	// Config is an opaque config that is specific to the proxy process being run.
	// It can be used to pass arbitrary configuration for this specific upstream
	// to the proxy.
	Config map[string]interface{} `json:"config"`

	// Mesh Gateway Configuration
	MeshGateway *MeshGatewayConfig `json:"mesh_gateway"`
}

type MeshGatewayConfig struct {
	// Mesh Gateway Mode
	Mode *string `json:"mode"`
}

type TransparentProxyConfig struct {
	// The port of the listener where outbound application traffic is being redirected to.
	OutboundListenerPort *int `json:"outbound_listener_port"`

	// DialedDirectly indicates whether transparent proxies can dial this proxy instance directly.
	// The discovery chain is not considered when dialing a service instance directly.
	// This setting is useful when addressing stateful services, such as a database cluster with a leader node.
	DialedDirectly *bool `json:"dialed_directly"`
}

// ExposeConfig describes HTTP paths to expose through Envoy outside of Connect.
// Users can expose individual paths and/or all HTTP/GRPC paths for checks.
type ExposeConfig struct {
	// Checks defines whether paths associated with Consul checks will be exposed.
	// This flag triggers exposing all HTTP and GRPC check paths registered for the service.
	Checks *bool `json:"checks"`

	// Port defines the port of the proxy's listener for exposed paths.
	Port *int `json:"port"`

	// Paths is the list of paths exposed through the proxy.
	Paths []ExposePath `json:"paths"`
}

type ExposePath struct {
	// ListenerPort defines the port of the proxy's listener for exposed paths.
	ListenerPort *int `json:"listener_port"`

	// Path is the path to expose through the proxy, ie. "/metrics."
	Path *string `json:"path"`

	// Protocol describes the upstream's service protocol.
	Protocol *string `json:"protocol"`

	// LocalPathPort is the port that the service is listening on for the given path.
	LocalPathPort *int `json:"local_path_port"`
}

// AutoEncrypt is the agent-global auto_encrypt configuration.
type AutoEncrypt struct {
	// TLS enables receiving certificates for clients from servers
	TLS *bool `json:"tls"`

	// Additional DNS SAN entries that clients request for their certificates.
	DNSSAN []string `json:"dns_san"`

	// Additional IP SAN entries that clients request for their certificates.
	IPSAN []string `json:"ip_san"`

	// AllowTLS enables the RPC endpoint on the server to answer
	// AutoEncrypt.Sign requests.
	AllowTLS *bool `json:"allow_tls"`
}

// Connect is the agent-global connect configuration.
type Connect struct {
	// Enabled opts the agent into connect. It should be set on all clients and
	// servers in a cluster for correct connect operation.
	Enabled                         *bool                  `json:"enabled"`
	CAProvider                      *string                `json:"ca_provider"`
	CAConfig                        map[string]interface{} `json:"ca_config"`
	MeshGatewayWANFederationEnabled *bool                  `json:"enable_mesh_gateway_wan_federation"`
	CAAuthFileDirs                  []string               `json:"ca_auth_file_dirs"`

	// TestCALeafRootChangeSpread controls how long after a CA roots change before new leaf certs will be generated.
	// This is only tuned in tests, generally set to 1ns to make tests deterministic with when to expect updated leaf
	// certs by. This configuration is not exposed to users (not documented, and agent/config/default.go will override it)
	TestCALeafRootChangeSpread *string `json:"test_ca_leaf_root_change_spread"`
}

// SOA is the configuration of SOA for DNS
type SOA struct {
	Refresh *uint32 `json:"refresh"`
	Retry   *uint32 `json:"retry"`
	Expire  *uint32 `json:"expire"`
	Minttl  *uint32 `json:"min_ttl"`
}

type DNS struct {
	AllowStale         *bool             `json:"allow_stale"`
	ARecordLimit       *int              `json:"a_record_limit"`
	DisableCompression *bool             `json:"disable_compression"`
	EnableTruncate     *bool             `json:"enable_truncate"`
	MaxStale           *string           `json:"max_stale"`
	NodeTTL            *string           `json:"node_ttl"`
	OnlyPassing        *bool             `json:"only_passing"`
	RecursorStrategy   *string           `json:"recursor_strategy"`
	RecursorTimeout    *string           `json:"recursor_timeout"`
	ServiceTTL         map[string]string `json:"service_ttl"`
	UDPAnswerLimit     *int              `json:"udp_answer_limit"`
	NodeMetaTXT        *bool             `json:"enable_additional_node_meta_txt"`
	SOA                *SOA              `json:"soa"`
	UseCache           *bool             `json:"use_cache"`
	CacheMaxAge        *string           `json:"cache_max_age"`

	// Enterprise Only
	PreferNamespace *bool `json:"prefer_namespace"`
}

type HTTPConfig struct {
	BlockEndpoints     []string          `json:"block_endpoints"`
	AllowWriteHTTPFrom []string          `json:"allow_write_http_from"`
	ResponseHeaders    map[string]string `json:"response_headers"`
	UseCache           *bool             `json:"use_cache"`
	MaxHeaderBytes     *int              `json:"max_header_bytes"`
}

type Performance struct {
	LeaveDrainTime        *string `json:"leave_drain_time"`
	RaftMultiplier        *int    `json:"raft_multiplier"` // The builder checks the range.
	RPCHoldTimeout        *string `json:"rpc_hold_timeout"`
	GRPCKeepaliveInterval *string `json:"grpc_keepalive_interval"`
	GRPCKeepaliveTimeout  *string `json:"grpc_keepalive_timeout"`
}

type Telemetry struct {
	CirconusAPIApp                     *string  `json:"circonus_api_app"`
	CirconusAPITokenFile               *string  `json:"circonus_api_token_file"`
	CirconusAPIURL                     *string  `json:"circonus_api_url"`
	CirconusBrokerID                   *string  `json:"circonus_broker_id"`
	CirconusBrokerSelectTag            *string  `json:"circonus_broker_select_tag"`
	CirconusCheckDisplayName           *string  `json:"circonus_check_display_name"`
	CirconusCheckForceMetricActivation *string  `json:"circonus_check_force_metric_activation"`
	CirconusCheckID                    *string  `json:"circonus_check_id"`
	CirconusCheckInstanceID            *string  `json:"circonus_check_instance_id"`
	CirconusCheckSearchTag             *string  `json:"circonus_check_search_tag"`
	CirconusCheckTags                  *string  `json:"circonus_check_tags"`
	CirconusSubmissionInterval         *string  `json:"circonus_submission_interval"`
	CirconusSubmissionURL              *string  `json:"circonus_submission_url"`
	DisableHostname                    *bool    `json:"disable_hostname"`
	EnableHostMetrics                  *bool    `json:"enable_host_metrics"`
	DogstatsdAddr                      *string  `json:"dogstatsd_addr"`
	DogstatsdTags                      []string `json:"dogstatsd_tags"`
	RetryFailedConfiguration           *bool    `json:"retry_failed_connection"`
	FilterDefault                      *bool    `json:"filter_default"`
	PrefixFilter                       []string `json:"prefix_filter"`
	MetricsPrefix                      *string  `json:"metrics_prefix"`
	PrometheusRetentionTime            *string  `json:"prometheus_retention_time"`
	StatsdAddr                         *string  `json:"statsd_address"`
	StatsiteAddr                       *string  `json:"statsite_address"`
}

type Ports struct {
	DNS            *int `json:"dns"`
	HTTP           *int `json:"http"`
	HTTPS          *int `json:"https"`
	SerfLAN        *int `json:"serf_lan"`
	SerfWAN        *int `json:"serf_wan"`
	Server         *int `json:"server"`
	GRPC           *int `json:"grpc"`
	GRPCTLS        *int `json:"grpc_tls"`
	ProxyMinPort   *int `json:"proxy_min_port"`
	ProxyMaxPort   *int `json:"proxy_max_port"`
	SidecarMinPort *int `json:"sidecar_min_port"`
	SidecarMaxPort *int `json:"sidecar_max_port"`
	ExposeMinPort  *int `json:"expose_min_port"`
	ExposeMaxPort  *int `json:"expose_max_port"`
}

type UnixSocket struct {
	Group *string `json:"group"`
	Mode  *string `json:"mode"`
	User  *string `json:"user"`
}

type RequestLimits struct {
	Mode      *string  `json:"mode"`
	ReadRate  *float64 `json:"read_rate"`
	WriteRate *float64 `json:"write_rate"`
}

type Limits struct {
	HTTPMaxConnsPerClient *int          `json:"http_max_conns_per_client"`
	HTTPSHandshakeTimeout *string       `json:"https_handshake_timeout"`
	GRPCMaxConnsPerClient *int          `json:"grpc_max_conns_per_client"`
	GRPCHandshakeTimeout  *string       `json:"grpc_handshake_timeout"`
	RequestLimits         RequestLimits `json:"request_limits"`
	RPCClientTimeout      *string       `json:"rpc_client_timeout"`
	RPCHandshakeTimeout   *string       `json:"rpc_handshake_timeout"`
	RPCMaxBurst           *int          `json:"rpc_max_burst"`
	RPCMaxConnsPerClient  *int          `json:"rpc_max_conns_per_client"`
	RPCRate               *float64      `json:"rpc_rate"`
	KVMaxValueSize        *uint64       `json:"kv_max_value_size"`
	TxnMaxReqLen          *uint64       `json:"txn_max_req_len"`
}

type Segment struct {
	Advertise   *string `json:"advertise"`
	Bind        *string `json:"bind"`
	Name        *string `json:"name"`
	Port        *int    `json:"port"`
	RPCListener *bool   `json:"rpc_listener"`
}

type ACL struct {
	Enabled                *bool   `json:"enabled"`
	TokenReplication       *bool   `json:"enable_token_replication"`
	PolicyTTL              *string `json:"policy_ttl"`
	RoleTTL                *string `json:"role_ttl"`
	TokenTTL               *string `json:"token_ttl"`
	DownPolicy             *string `json:"down_policy"`
	DefaultPolicy          *string `json:"default_policy"`
	EnableKeyListPolicy    *bool   `json:"enable_key_list_policy"`
	Tokens                 Tokens  `json:"tokens"`
	EnableTokenPersistence *bool   `json:"enable_token_persistence"`

	// Enterprise Only
	MSPDisableBootstrap *bool `json:"msp_disable_bootstrap"`
}

// Tokens holds the paths of the files with the ACL tokens of the agent. A
// secret comes only from a file (ADR-0008).
type Tokens struct {
	InitialManagementFile      *string `json:"initial_management_file"`
	ReplicationFile            *string `json:"replication_file"`
	AgentRecoveryFile          *string `json:"agent_recovery_file"`
	DefaultFile                *string `json:"default_file"`
	AgentFile                  *string `json:"agent_file"`
	ConfigFileRegistrationFile *string `json:"config_file_service_registration_file"`
	DNSFile                    *string `json:"dns_file"`

	// Enterprise Only
	ManagedServiceProvider []ServiceProviderToken `json:"managed_service_provider"`
}

// ServiceProviderToken groups an accessor and secret for a service provider token. Enterprise Only
type ServiceProviderToken struct {
	AccessorID   *string `json:"accessor_id"`
	SecretIDFile *string `json:"secret_id_file"`
}

// Secrets holds the secrets that the servers send to a client agent with
// auto-config. A configuration file gives a secret only as the path of a
// file, so the decoder skips this struct.
type Secrets struct {
	InitialManagementToken *string
	AgentRecoveryToken     *string
	ReplicationToken       *string
	DefaultToken           *string
	AgentToken             *string
	EncryptKey             *string
	ManagedServiceProvider []ServiceProviderSecret
}

// ServiceProviderSecret is a service provider token from auto-config.
type ServiceProviderSecret struct {
	AccessorID *string
	SecretID   *string
}

type ConfigEntries struct {
	// Bootstrap is the list of config_entries that should only be persisted to
	// cluster on initial startup of a new leader if no such config exists
	// already. The type is map not structs.ConfigEntry for decoding reasons - we
	// need to figure out the right concrete type before we can decode it
	// unabiguously.
	Bootstrap []map[string]interface{} `json:"bootstrap"`
}

// Audit allows us to enable and define destinations for auditing
type Audit struct {
	Enabled    *bool                `json:"enabled"`
	Sinks      map[string]AuditSink `json:"sink"`
	RPCEnabled *bool                `json:"rpc_enabled"`
}

// AuditSink can be provided multiple times to define pipelines for auditing
type AuditSink struct {
	Type              *string `json:"type"`
	Format            *string `json:"format"`
	Path              *string `json:"path"`
	DeliveryGuarantee *string `json:"delivery_guarantee"`
	Mode              *string `json:"mode"`
	RotateBytes       *int    `json:"rotate_bytes"`
	RotateDuration    *string `json:"rotate_duration"`
	RotateMaxFiles    *int    `json:"rotate_max_files"`
}

type AutoConfigRaw struct {
	Enabled         *bool                      `json:"enabled"`
	IntroTokenFile  *string                    `json:"intro_token_file"`
	ServerAddresses []string                   `json:"server_addresses"`
	DNSSANs         []string                   `json:"dns_sans"`
	IPSANs          []string                   `json:"ip_sans"`
	Authorization   AutoConfigAuthorizationRaw `json:"authorization"`
}

type AutoConfigAuthorizationRaw struct {
	Enabled *bool                   `json:"enabled"`
	Static  AutoConfigAuthorizerRaw `json:"static"`
}

type AutoConfigAuthorizerRaw struct {
	ClaimAssertions []string `json:"claim_assertions"`
	AllowReuse      *bool    `json:"allow_reuse"`

	// Fields to be shared with the JWT Auth Method
	JWTSupportedAlgs     []string          `json:"jwt_supported_algs"`
	BoundAudiences       []string          `json:"bound_audiences"`
	ClaimMappings        map[string]string `json:"claim_mappings"`
	ListClaimMappings    map[string]string `json:"list_claim_mappings"`
	OIDCDiscoveryURL     *string           `json:"oidc_discovery_url"`
	OIDCDiscoveryCACert  *string           `json:"oidc_discovery_ca_cert"`
	JWKSURL              *string           `json:"jwks_url"`
	JWKSCACert           *string           `json:"jwks_ca_cert"`
	JWTValidationPubKeys []string          `json:"jwt_validation_pub_keys"`
	BoundIssuer          *string           `json:"bound_issuer"`
	ExpirationLeeway     *string           `json:"expiration_leeway"`
	NotBeforeLeeway      *string           `json:"not_before_leeway"`
	ClockSkewLeeway      *string           `json:"clock_skew_leeway"`
}

type RPC struct {
	EnableStreaming *bool `json:"enable_streaming"`
}

type TLSProtocolConfig struct {
	CAFile               *string `json:"ca_file"`
	CAPath               *string `json:"ca_path"`
	CertFile             *string `json:"cert_file"`
	KeyFile              *string `json:"key_file"`
	TLSMinVersion        *string `json:"tls_min_version"`
	TLSCipherSuites      *string `json:"tls_cipher_suites"`
	VerifyIncoming       *bool   `json:"verify_incoming"`
	VerifyOutgoing       *bool   `json:"verify_outgoing"`
	VerifyServerHostname *bool   `json:"verify_server_hostname"`
	UseAutoCert          *bool   `json:"use_auto_cert"`
}

type TLS struct {
	Defaults    TLSProtocolConfig `json:"defaults"`
	InternalRPC TLSProtocolConfig `json:"internal_rpc"`
	HTTPS       TLSProtocolConfig `json:"https"`
	GRPC        TLSProtocolConfig `json:"grpc"`
}

type Peering struct {
	Enabled *bool `json:"enabled"`

	// TestAllowPeerRegistrations controls whether CatalogRegister endpoints allow registrations for objects with `PeerName`
	// This always gets overridden in NonUserSource()
	TestAllowPeerRegistrations *bool `json:"test_allow_peer_registrations"`
}

type XDS struct {
	UpdateMaxPerSecond *float64 `json:"update_max_per_second"`
}

type RaftLogStoreRaw struct {
	Backend         *string `json:"backend"`
	DisableLogCache *bool   `json:"disable_log_cache"`

	Verification RaftLogStoreVerificationRaw `json:"verification"`

	BoltDBConfig RaftBoltDBConfigRaw `json:"boltdb"`

	WALConfig RaftWALConfigRaw `json:"wal"`
}

type RaftLogStoreVerificationRaw struct {
	Enabled  *bool   `json:"enabled"`
	Interval *string `json:"interval"`
}

type RaftBoltDBConfigRaw struct {
	NoFreelistSync *bool `json:"no_freelist_sync"`
}

type RaftWALConfigRaw struct {
	SegmentSizeMB *int `json:"segment_size_mb"`
}

type License struct {
	Enabled *bool `json:"enabled"`
}

type Reporting struct {
	License License `json:"license"`
}
