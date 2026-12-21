// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// ServiceKind is the kind of a service that the agent registers.
type ServiceKind string

const (
	// ServiceKindTypical is a typical service. Its value is empty, so a
	// service in the catalog that has no kind is a typical service.
	ServiceKindTypical ServiceKind = ""

	// ServiceKindConnectProxy is a proxy of the Connect feature. This service
	// is a proxy for a different service and uses the Connect protocol.
	ServiceKindConnectProxy ServiceKind = "connect-proxy"

	// ServiceKindMeshGateway is a mesh gateway of the Connect feature. This
	// service sends connections to their destination. It uses the SNI header
	// that other Connect proxies set.
	ServiceKindMeshGateway ServiceKind = "mesh-gateway"

	// ServiceKindTerminatingGateway is a terminating gateway of the Connect
	// feature. This service sends connections to services outside the mesh.
	ServiceKindTerminatingGateway ServiceKind = "terminating-gateway"

	// ServiceKindIngressGateway is an ingress gateway of the Connect feature.
	// This service accepts connections into the mesh. The `ingress-gateway`
	// configuration entry sets its configuration.
	ServiceKindIngressGateway ServiceKind = "ingress-gateway"

	// ServiceKindAPIGateway is an API gateway of the Connect feature. This
	// service accepts connections into the mesh. The `api-gateway`
	// configuration entry sets its configuration.
	ServiceKindAPIGateway ServiceKind = "api-gateway"
)

// UpstreamDestType is the type of the discovery of an upstream.
type UpstreamDestType string

const (
	// UpstreamDestTypeService finds the instances with a lookup of the healthy
	// services.
	UpstreamDestTypeService UpstreamDestType = "service"

	// UpstreamDestTypePreparedQuery finds the instances with a prepared query.
	UpstreamDestTypePreparedQuery UpstreamDestType = "prepared_query"
)

// AgentCheck is a check that the agent knows.
type AgentCheck struct {
	Node        string
	CheckID     string
	Name        string
	Status      string
	Notes       string
	Output      string
	ServiceID   string
	ServiceName string
	Type        string
	ExposedPort int
	Definition  HealthCheckDefinition
	Namespace   string `json:",omitempty"`
	Partition   string `json:",omitempty"`
}

// AgentWeights are the optional weights of a service.
type AgentWeights struct {
	Passing int
	Warning int
}

// AgentService is a service that the agent knows.
type AgentService struct {
	Kind              ServiceKind `json:",omitempty"`
	ID                string
	Service           string
	Tags              []string
	Meta              map[string]string
	Port              int
	Address           string
	SocketPath        string                    `json:",omitempty"`
	TaggedAddresses   map[string]ServiceAddress `json:",omitempty"`
	Weights           AgentWeights
	EnableTagOverride bool
	CreateIndex       uint64                          `json:",omitempty" bexpr:"-"`
	ModifyIndex       uint64                          `json:",omitempty" bexpr:"-"`
	ContentHash       string                          `json:",omitempty" bexpr:"-"`
	Proxy             *AgentServiceConnectProxyConfig `json:",omitempty"`
	Connect           *AgentServiceConnect            `json:",omitempty"`
	PeerName          string                          `json:",omitempty"`
	// The hash does not include the namespace. Only the lookup of one service
	// sets ContentHash. If a different lookup sets ContentHash, add the
	// namespace to the hash.
	Namespace string `json:",omitempty" bexpr:"-" hash:"ignore"`
	Partition string `json:",omitempty" bexpr:"-" hash:"ignore"`
	// Datacenter is only in a response. The agent ignores it in a request.
	Datacenter string    `json:",omitempty" bexpr:"-" hash:"ignore"`
	Locality   *Locality `json:",omitempty" bexpr:"-" hash:"ignore"`
}

// AgentServiceChecksInfo holds a service, its checks and their combined
// status.
type AgentServiceChecksInfo struct {
	AggregatedStatus string
	Service          *AgentService
	Checks           HealthChecks
}

// AgentServiceConnect is the Connect configuration of a service.
type AgentServiceConnect struct {
	Native         bool                      `json:",omitempty"`
	SidecarService *AgentServiceRegistration `json:",omitempty" bexpr:"-"`
}

// AgentServiceConnectProxyConfig is the proxy configuration in the definition
// or the response of a `connect-proxy` service.
type AgentServiceConnectProxyConfig struct {
	EnvoyExtensions        []EnvoyExtension        `json:",omitempty"`
	DestinationServiceName string                  `json:",omitempty"`
	DestinationServiceID   string                  `json:",omitempty"`
	LocalServiceAddress    string                  `json:",omitempty"`
	LocalServicePort       int                     `json:",omitempty"`
	LocalServiceSocketPath string                  `json:",omitempty"`
	Mode                   ProxyMode               `json:",omitempty"`
	TransparentProxy       *TransparentProxyConfig `json:",omitempty"`
	Config                 map[string]interface{}  `json:",omitempty" bexpr:"-"`
	Upstreams              []Upstream              `json:",omitempty"`
	MeshGateway            MeshGatewayConfig       `json:",omitempty"`
	Expose                 ExposeConfig            `json:",omitempty"`
	AccessLogs             *AccessLogsConfig       `json:",omitempty"`
}

const (
	// MemberTagKeyACLMode is the tag key that shows the ACL mode of the agent.
	// Its value is one of the MemberACLMode constants. If the key is not
	// there, the mode is ACLModeUnknown.
	MemberTagKeyACLMode = "acls"

	// MemberTagKeyRole is the tag key that shows if the member is a server.
	MemberTagKeyRole = "role"

	// MemberTagValueRoleServer is the value of MemberTagKeyRole that shows
	// that the member is a server.
	MemberTagValueRoleServer = "miso"

	// MemberTagValueRoleClient is the value of MemberTagKeyRole that shows
	// that the member is a client.
	MemberTagValueRoleClient = "node"

	// MemberTagKeyDatacenter is the tag key that shows the datacenter of the
	// member.
	MemberTagKeyDatacenter = "dc"

	// MemberTagKeySegment is the tag key that shows the network segment of the
	// member. Only Consul Enterprise has network segments.
	MemberTagKeySegment = "segment"

	// MemberTagKeyPartition is the tag key that shows the partition of the
	// member. Only Consul Enterprise has partitions.
	MemberTagKeyPartition = "ap"

	// MemberTagKeyBootstrap is the tag key that shows if the agent started
	// with the `bootstrap` configuration.
	MemberTagKeyBootstrap = "bootstrap"
	// MemberTagValueBootstrap is the value of MemberTagKeyBootstrap when the
	// agent started with the `bootstrap` configuration.
	MemberTagValueBootstrap = "1"

	// MemberTagKeyBootstrapExpect is the tag key that shows if the agent
	// started with a `bootstrap_expect` configuration that is not zero. Its
	// value is that configuration value as a string.
	MemberTagKeyBootstrapExpect = "expect"

	// MemberTagKeyUseTLS is the tag key that shows if the agent uses TLS.
	MemberTagKeyUseTLS = "use_tls"
	// MemberTagValueUseTLS is the value of MemberTagKeyUseTLS when the agent
	// uses TLS. A different value shows that the agent does not use TLS.
	MemberTagValueUseTLS = "1"

	// MemberTagKeyReadReplica is the tag key that shows if the member is a
	// read replica server. A read replica does not vote in Raft. Only Consul
	// Enterprise has read replicas.
	MemberTagKeyReadReplica = "read_replica"
	// MemberTagValueReadReplica is the value of MemberTagKeyReadReplica when
	// the member is a read replica. A different value shows that it is not a
	// read replica. Only Consul Enterprise has read replicas.
	MemberTagValueReadReplica = "1"
)

// MemberACLMode is the ACL mode of a member.
type MemberACLMode string

const (
	// ACLModeDisabled shows that the agent has no ACLs.
	ACLModeDisabled MemberACLMode = "0"
	// ACLModeEnabled shows that the agent uses the ACL system of v1.4.0 and
	// later.
	ACLModeEnabled MemberACLMode = "1"
	// ACLModeLegacy is an old mode. Do not use it. The ACLMode method
	// returns ACLModeUnknown for this value.
	ACLModeLegacy MemberACLMode = "2"
	// ACLModeUnknown shows that the tags of the member have no ACL mode.
	// Consul versions before v1.4.0 do not set the mode.
	ACLModeUnknown MemberACLMode = "3"
)

// AgentMember is a cluster member that the agent knows.
type AgentMember struct {
	Name string
	Addr string
	Port uint16
	Tags map[string]string
	// Status is the status of the member. It is the same as the
	// `MemberStatus` type of `github.com/hashicorp/serf/serf`. The values are:
	//
	// 	  AgentMemberNone    = 0
	//	  AgentMemberAlive   = 1
	//	  AgentMemberLeaving = 2
	//	  AgentMemberLeft    = 3
	//	  AgentMemberFailed  = 4
	Status      int
	ProtocolMin uint8
	ProtocolMax uint8
	ProtocolCur uint8
	DelegateMin uint8
	DelegateMax uint8
	DelegateCur uint8
}

// ACLMode returns the ACL mode of the agent.
func (m *AgentMember) ACLMode() MemberACLMode {
	// If the key is not there, mode is empty and the default case applies.
	mode := m.Tags[MemberTagKeyACLMode]

	switch MemberACLMode(mode) {
	case ACLModeDisabled:
		return ACLModeDisabled
	case ACLModeEnabled:
		return ACLModeEnabled
	default:
		return ACLModeUnknown
	}
}

// IsConsulServer returns true when this member is a server.
func (m *AgentMember) IsConsulServer() bool {
	return m.Tags[MemberTagKeyRole] == MemberTagValueRoleServer
}

// AllSegments selects all the segments in MembersOpts.
const AllSegments = "_all"

// MembersOpts holds the options of a query for members.
type MembersOpts struct {
	// WAN shows the members of the WAN.
	WAN bool

	// Segment is the LAN segment of the members. Set it to AllSegments to
	// show the members of all the segments.
	Segment string

	Filter string
}

// AgentServiceRegistration holds the data to register a new service.
type AgentServiceRegistration struct {
	Kind              ServiceKind               `json:",omitempty"`
	ID                string                    `json:",omitempty"`
	Name              string                    `json:",omitempty"`
	Tags              []string                  `json:",omitempty"`
	Port              int                       `json:",omitempty"`
	Address           string                    `json:",omitempty"`
	SocketPath        string                    `json:",omitempty"`
	TaggedAddresses   map[string]ServiceAddress `json:",omitempty"`
	EnableTagOverride bool                      `json:",omitempty"`
	Meta              map[string]string         `json:",omitempty"`
	Weights           *AgentWeights             `json:",omitempty"`
	Check             *AgentServiceCheck
	Checks            AgentServiceChecks
	Proxy             *AgentServiceConnectProxyConfig `json:",omitempty"`
	Connect           *AgentServiceConnect            `json:",omitempty"`
	Namespace         string                          `json:",omitempty" bexpr:"-" hash:"ignore"`
	Partition         string                          `json:",omitempty" bexpr:"-" hash:"ignore"`
	Locality          *Locality                       `json:",omitempty" bexpr:"-" hash:"ignore"`
}

// ServiceRegisterOpts holds more options for the registration of a service.
type ServiceRegisterOpts struct {
	// ReplaceExistingChecks tells the agent to delete the checks that the
	// registration does not include. So you can register a service and its
	// checks again, and you do not deregister the old checks manually.
	ReplaceExistingChecks bool

	// Token is the ACL token of the registration. The agent keeps it with
	// the service, and uses it to sync the service to the catalog. An empty
	// value means the token of the client.
	Token string

	// ctx is an optional context for the HTTP request. Use WithContext to set
	// it.
	ctx context.Context
}

// WithContext returns a copy of the options with the context ctx for the
// request.
func (o ServiceRegisterOpts) WithContext(ctx context.Context) ServiceRegisterOpts {
	o.ctx = ctx
	return o
}

// AgentCheckRegistration holds the data to register a new check.
type AgentCheckRegistration struct {
	ID        string `json:",omitempty"`
	Name      string `json:",omitempty"`
	Notes     string `json:",omitempty"`
	ServiceID string `json:",omitempty"`
	AgentServiceCheck
	Namespace string `json:",omitempty"`
	Partition string `json:",omitempty"`
}

// AgentServiceCheck is the definition of a check of a node or a service.
type AgentServiceCheck struct {
	CheckID                string              `json:",omitempty"`
	Name                   string              `json:",omitempty"`
	Args                   []string            `json:"ScriptArgs,omitempty"`
	DockerContainerID      string              `json:",omitempty"`
	Shell                  string              `json:",omitempty"` // Only supported for Docker.
	Interval               string              `json:",omitempty"`
	Timeout                string              `json:",omitempty"`
	TTL                    string              `json:",omitempty"`
	HTTP                   string              `json:",omitempty"`
	Header                 map[string][]string `json:",omitempty"`
	Method                 string              `json:",omitempty"`
	Body                   string              `json:",omitempty"`
	TCP                    string              `json:",omitempty"`
	TCPUseTLS              bool                `json:",omitempty"`
	UDP                    string              `json:",omitempty"`
	Status                 string              `json:",omitempty"`
	Notes                  string              `json:",omitempty"`
	TLSServerName          string              `json:",omitempty"`
	TLSSkipVerify          bool                `json:",omitempty"`
	GRPC                   string              `json:",omitempty"`
	GRPCUseTLS             bool                `json:",omitempty"`
	H2PING                 string              `json:",omitempty"`
	H2PingUseTLS           bool                `json:",omitempty"`
	AliasNode              string              `json:",omitempty"`
	AliasService           string              `json:",omitempty"`
	SuccessBeforePassing   int                 `json:",omitempty"`
	FailuresBeforeWarning  int                 `json:",omitempty"`
	FailuresBeforeCritical int                 `json:",omitempty"`

	// DeregisterCriticalServiceAfter is an optional time limit for a check of
	// a service. It uses the Go duration format, as Interval and TTL do. If
	// the check stays critical for more time than this limit, the agent
	// deregisters the service and all its checks.
	DeregisterCriticalServiceAfter string `json:",omitempty"`
}

// AgentServiceChecks is a list of service checks.
type AgentServiceChecks []*AgentServiceCheck

// AgentToken holds an ACL token to set on an agent.
type AgentToken struct {
	Token string
}

// MetricsInfo holds the metric values of the agent.
type MetricsInfo struct {
	Timestamp string
	Gauges    []GaugeValue
	Points    []PointValue
	Counters  []SampledValue
	Samples   []SampledValue
}

// GaugeValue holds one value that changes with time, for example the
// quantity of allocated memory.
type GaugeValue struct {
	Name   string
	Value  float32
	Labels map[string]string
}

// PointValue holds a series of points of a metric.
type PointValue struct {
	Name   string
	Points []float32
}

// SampledValue holds the data of a metric that increases with time, for
// example the number of requests to an HTTP endpoint.
type SampledValue struct {
	Name   string
	Count  int
	Sum    float64
	Min    float64
	Max    float64
	Mean   float64
	Stddev float64
	Labels map[string]string
}

// AgentAuthorizeParams are the parameters of a Connect authorization request.
type AgentAuthorizeParams struct {
	Target           string
	ClientCertURI    string
	ClientCertSerial string
}

// AgentAuthorize is the response of a Connect authorization request.
type AgentAuthorize struct {
	Authorized bool
	Reason     string
}

// ConnectProxyConfig is the response that holds the proxy configuration of
// the local agent.
type ConnectProxyConfig struct {
	ProxyServiceID    string
	TargetServiceID   string
	TargetServiceName string
	ContentHash       string
	Config            map[string]interface{} `bexpr:"-"`
	Upstreams         []Upstream
}

// Upstream is the configuration of an upstream of a proxy.
type Upstream struct {
	DestinationType      UpstreamDestType `json:",omitempty"`
	DestinationPartition string           `json:",omitempty"`
	DestinationNamespace string           `json:",omitempty"`
	DestinationPeer      string           `json:",omitempty"`
	DestinationName      string
	Datacenter           string                 `json:",omitempty"`
	LocalBindAddress     string                 `json:",omitempty"`
	LocalBindPort        int                    `json:",omitempty"`
	LocalBindSocketPath  string                 `json:",omitempty"`
	LocalBindSocketMode  string                 `json:",omitempty"`
	Config               map[string]interface{} `json:",omitempty" bexpr:"-"`
	MeshGateway          MeshGatewayConfig      `json:",omitempty"`
	CentrallyConfigured  bool                   `json:",omitempty" bexpr:"-"`
}

// Agent gives access to the agent endpoints.
type Agent struct {
	c *Client

	// nameLock guards nodeName. Two goroutines can call NodeName at the same
	// time.
	nameLock sync.Mutex

	// nodeName is the cached node name of the agent.
	nodeName string
}

// Agent returns a handle to the agent endpoints.
func (c *Client) Agent() *Agent {
	return &Agent{c: c}
}

// Self returns the data that the agent has about itself.
func (a *Agent) Self() (map[string]map[string]interface{}, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/self")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	var out map[string]map[string]interface{}
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Host returns data about the host of the agent, for example the CPU, the
// memory and the disk. It needs an ACL token with `operator:read`.
func (a *Agent) Host() (map[string]interface{}, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/host")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Version returns data about the version and the build of the agent.
func (a *Agent) Version() (map[string]interface{}, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/version")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Metrics returns the current internal metrics of the agent.
func (a *Agent) Metrics() (*MetricsInfo, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/metrics")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out *MetricsInfo
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// MetricsStream returns a reader with a stream of metrics in JSON. The stream
// continues until ctx ends. The caller must close the reader.
func (a *Agent) MetricsStream(ctx context.Context) (io.ReadCloser, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/metrics/stream")
	_, resp, err := a.c.doRequestContext(ctx, r)
	if err != nil {
		return nil, err
	}
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Reload tells the agent to load its configuration again.
func (a *Agent) Reload() error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/reload")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// NodeName returns the node name of the agent.
func (a *Agent) NodeName() (string, error) {
	a.nameLock.Lock()
	cached := a.nodeName
	a.nameLock.Unlock()
	if cached != "" {
		return cached, nil
	}
	info, err := a.Self()
	if err != nil {
		return "", err
	}
	name, ok := info["Config"]["NodeName"].(string)
	if !ok {
		return "", errors.New("the agent response has no NodeName string in Config")
	}
	a.nameLock.Lock()
	a.nodeName = name
	a.nameLock.Unlock()
	return name, nil
}

// Checks returns the checks that the agent has.
func (a *Agent) Checks() (map[string]*AgentCheck, error) {
	return a.ChecksWithFilter("")
}

// ChecksWithFilter returns the checks of the agent that match the filter
// expression.
func (a *Agent) ChecksWithFilter(filter string) (map[string]*AgentCheck, error) {
	return a.ChecksWithFilterOpts(filter, nil)
}

// ChecksWithFilterOpts returns the checks of the agent that match the filter
// expression. It uses the query options q.
func (a *Agent) ChecksWithFilterOpts(filter string, q *QueryOptions) (map[string]*AgentCheck, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/checks")
	r.setQueryOptions(q)
	r.filterQuery(filter)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out map[string]*AgentCheck
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Services returns the services that the agent has.
func (a *Agent) Services() (map[string]*AgentService, error) {
	return a.ServicesWithFilter("")
}

// ServicesWithFilter returns the services of the agent that match the filter
// expression.
func (a *Agent) ServicesWithFilter(filter string) (map[string]*AgentService, error) {
	return a.ServicesWithFilterOpts(filter, nil)
}

// ServicesWithFilterOpts returns the services of the agent that match the
// filter expression. It uses the query options q.
func (a *Agent) ServicesWithFilterOpts(filter string, q *QueryOptions) (map[string]*AgentService, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/services")
	r.setQueryOptions(q)
	r.filterQuery(filter)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out map[string]*AgentService
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}

	return out, nil
}

// AgentHealthServiceByID returns the combined health status and the data of
// the service with the ID serviceID. The results are:
//   - The service is not there: (critical, nil, nil).
//   - The service is there: (critical, passing or warning, data, nil).
//   - Other cases: an error.
func (a *Agent) AgentHealthServiceByID(serviceID string) (string, *AgentServiceChecksInfo, error) {
	return a.AgentHealthServiceByIDOpts(serviceID, nil)
}

// AgentHealthServiceByIDOpts is the same as AgentHealthServiceByID. It uses
// the query options q.
func (a *Agent) AgentHealthServiceByIDOpts(serviceID string, q *QueryOptions) (string, *AgentServiceChecksInfo, error) {
	path := fmt.Sprintf("/v1/agent/health/service/id/%v", serviceID)
	r := a.c.newRequest(http.MethodGet, path)
	r.setQueryOptions(q)
	r.params.Add("format", "json")
	r.header.Set("Accept", "application/json")
	// Do not use requireHTTPCodes here. The code reads the response body, and
	// requireHTTPCodes reads and discards the body on an error.
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return "", nil, err
	}
	defer closeResponseBody(resp)
	// The agent does not have the service.
	if resp.StatusCode == http.StatusNotFound {
		return HealthCritical, nil, nil
	}
	var out *AgentServiceChecksInfo
	if err := decodeBody(resp, &out); err != nil {
		return HealthCritical, out, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return HealthPassing, out, nil
	case http.StatusTooManyRequests:
		return HealthWarning, out, nil
	case http.StatusServiceUnavailable:
		return HealthCritical, out, nil
	}
	return HealthCritical, out, fmt.Errorf("unexpected error code %v for %s", resp.StatusCode, path)
}

// AgentHealthServiceByName returns the combined health status of all the
// services with the name service, and their data. The results are:
//   - No service is there: (critical, empty, nil).
//   - A service is there: (critical, passing or warning, data, nil).
//   - Other cases: an error.
func (a *Agent) AgentHealthServiceByName(service string) (string, []AgentServiceChecksInfo, error) {
	return a.AgentHealthServiceByNameOpts(service, nil)
}

// AgentHealthServiceByNameOpts is the same as AgentHealthServiceByName. It
// uses the query options q.
func (a *Agent) AgentHealthServiceByNameOpts(service string, q *QueryOptions) (string, []AgentServiceChecksInfo, error) {
	path := fmt.Sprintf("/v1/agent/health/service/name/%v", service)
	r := a.c.newRequest(http.MethodGet, path)
	r.setQueryOptions(q)
	r.params.Add("format", "json")
	r.header.Set("Accept", "application/json")
	// Do not use requireHTTPCodes here. The code reads the response body, and
	// requireHTTPCodes reads and discards the body on an error.
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return "", nil, err
	}
	defer closeResponseBody(resp)
	// The agent does not have a service with this name.
	if resp.StatusCode == http.StatusNotFound {
		return HealthCritical, nil, nil
	}
	var out []AgentServiceChecksInfo
	if err := decodeBody(resp, &out); err != nil {
		return HealthCritical, out, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return HealthPassing, out, nil
	case http.StatusTooManyRequests:
		return HealthWarning, out, nil
	case http.StatusServiceUnavailable:
		return HealthCritical, out, nil
	}
	return HealthCritical, out, fmt.Errorf("unexpected error code %v for %s", resp.StatusCode, path)
}

// Service returns a service of the agent. It can block on the hash of the
// service.
//
// This query is not usual. The data is local to the agent, so it has no Raft
// index. So the query blocks on the hash of the object, not on an index.
func (a *Agent) Service(serviceID string, q *QueryOptions) (*AgentService, *QueryMeta, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/service/"+serviceID)
	r.setQueryOptions(q)
	rtt, resp, err := a.c.doRequest(r)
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

	var out *AgentService
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}

	return out, qm, nil
}

// Members returns the gossip members that the agent knows. Set wan to get the
// WAN members from a server.
func (a *Agent) Members(wan bool) ([]*AgentMember, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/members")
	if wan {
		r.params.Set("wan", "1")
	}
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out []*AgentMember
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// MembersOpts returns the gossip members that the agent knows. The options
// select the WAN, a segment or a filter.
func (a *Agent) MembersOpts(opts MembersOpts) ([]*AgentMember, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/members")
	r.params.Set("segment", opts.Segment)
	if opts.WAN {
		r.params.Set("wan", "1")
	}

	if opts.Filter != "" {
		r.params.Set("filter", opts.Filter)
	}

	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out []*AgentMember
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ServiceRegister registers a new service on the local agent.
func (a *Agent) ServiceRegister(service *AgentServiceRegistration) error {
	opts := ServiceRegisterOpts{
		ReplaceExistingChecks: false,
	}

	return a.serviceRegister(service, opts)
}

// ServiceRegisterOpts registers a new service on the local agent with more
// options.
func (a *Agent) ServiceRegisterOpts(service *AgentServiceRegistration, opts ServiceRegisterOpts) error {
	return a.serviceRegister(service, opts)
}

// serviceRegister sends the registration of service to the local agent.
func (a *Agent) serviceRegister(service *AgentServiceRegistration, opts ServiceRegisterOpts) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/service/register")
	r.obj = service
	r.ctx = opts.ctx
	if opts.ReplaceExistingChecks {
		r.params.Set("replace-existing-checks", "true")
	}
	if opts.Token != "" {
		r.header.Set("X-Miso-Token", opts.Token)
	}
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// ServiceDeregister deregisters a service from the local agent.
func (a *Agent) ServiceDeregister(serviceID string) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/service/deregister/"+serviceID)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// ServiceDeregisterOpts deregisters a service from the local agent. It uses
// the query options q.
func (a *Agent) ServiceDeregisterOpts(serviceID string, q *QueryOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/service/deregister/"+serviceID)
	r.setQueryOptions(q)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// PassTTL sets a TTL check to the `passing` state.
//
// This method is old. Use UpdateTTL. The old endpoint of this method can go
// away in a later version.
func (a *Agent) PassTTL(checkID, note string) error {
	return a.updateTTL(checkID, note, "pass")
}

// WarnTTL sets a TTL check to the `warning` state.
//
// This method is old. Use UpdateTTL. The old endpoint of this method can go
// away in a later version.
func (a *Agent) WarnTTL(checkID, note string) error {
	return a.updateTTL(checkID, note, "warn")
}

// FailTTL sets a TTL check to the `critical` state.
//
// This method is old. Use UpdateTTL. The old endpoint of this method can go
// away in a later version.
func (a *Agent) FailTTL(checkID, note string) error {
	return a.updateTTL(checkID, note, "fail")
}

// updateTTL updates the TTL of a check. It uses the old endpoint that Consul
// versions before 0.6.4 have. PassTTL, WarnTTL and FailTTL use it. Do not use
// it for new code. Use UpdateTTL.
func (a *Agent) updateTTL(checkID, note, status string) error {
	switch status {
	case "pass":
	case "warn":
	case "fail":
	default:
		return fmt.Errorf("invalid status: %s", status)
	}
	endpoint := fmt.Sprintf("/v1/agent/check/%s/%s", status, checkID)
	r := a.c.newRequest(http.MethodPut, endpoint)
	r.params.Set("note", note)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// checkUpdate is the body of a PUT request that updates a check.
type checkUpdate struct {
	// Status is one of the health states: HealthPassing (`passing`),
	// HealthWarning (`warning`) or HealthCritical (`critical`).
	Status string

	// Output is the output of the process that updated the TTL check. The UI
	// shows it to operators. It is different from the note of the check.
	Output string
}

// UpdateTTL updates the TTL of a check. It uses the endpoint that Consul
// 0.6.4 added. It also accepts the old status texts `pass`, `warn` and
// `fail`.
func (a *Agent) UpdateTTL(checkID, output, status string) error {
	return a.UpdateTTLOpts(checkID, output, status, nil)
}

// UpdateTTLOpts is the same as UpdateTTL. It uses the query options q.
func (a *Agent) UpdateTTLOpts(checkID, output, status string, q *QueryOptions) error {
	switch status {
	case "pass", HealthPassing:
		status = HealthPassing
	case "warn", HealthWarning:
		status = HealthWarning
	case "fail", HealthCritical:
		status = HealthCritical
	default:
		return fmt.Errorf("invalid status: %s", status)
	}

	endpoint := fmt.Sprintf("/v1/agent/check/update/%s", checkID)
	r := a.c.newRequest(http.MethodPut, endpoint)
	r.setQueryOptions(q)
	r.obj = &checkUpdate{
		Status: status,
		Output: output,
	}

	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// CheckRegister registers a new check on the local agent.
func (a *Agent) CheckRegister(check *AgentCheckRegistration) error {
	return a.CheckRegisterOpts(check, nil)
}

// CheckRegisterOpts registers a new check on the local agent. It uses the
// write options q. The agent keeps the token of q with the check, and uses it
// to sync the check to the catalog.
func (a *Agent) CheckRegisterOpts(check *AgentCheckRegistration, q *WriteOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/check/register")
	r.setWriteOptions(q)
	r.obj = check
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// CheckDeregister deregisters a check from the local agent.
func (a *Agent) CheckDeregister(checkID string) error {
	return a.CheckDeregisterOpts(checkID, nil)
}

// CheckDeregisterOpts deregisters a check from the local agent. It uses the
// query options q.
func (a *Agent) CheckDeregisterOpts(checkID string, q *QueryOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/check/deregister/"+checkID)
	r.setQueryOptions(q)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// Join tells the agent to try to join a different cluster member.
func (a *Agent) Join(addr string, wan bool) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/join/"+addr)
	if wan {
		r.params.Set("wan", "1")
	}
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// Leave tells the agent to leave the cluster correctly and to stop.
func (a *Agent) Leave() error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/leave")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// ForceLeaveOpts holds the options of a forced leave.
type ForceLeaveOpts struct {
	// Prune also removes the failed agent from the list of members.
	Prune bool

	// WAN sends the request only to the WAN pool.
	WAN bool
}

// ForceLeave tells the agent to remove a failed node.
func (a *Agent) ForceLeave(node string) error {
	return a.ForceLeaveOpts(node, ForceLeaveOpts{})
}

// ForceLeavePrune tells the agent to remove a failed node from the list of
// members.
func (a *Agent) ForceLeavePrune(node string) error {
	return a.ForceLeaveOpts(node, ForceLeaveOpts{Prune: true})
}

// ForceLeaveOpts tells the agent to remove a failed node. It can also remove
// the node fully from the list of members.
//
// This method is old. Use ForceLeaveOptions.
func (a *Agent) ForceLeaveOpts(node string, opts ForceLeaveOpts) error {
	return a.ForceLeaveOptions(node, opts, nil)
}

// ForceLeaveOptions tells the agent to remove a failed node. It can also
// remove the node fully from the list of members. It uses the query options
// q.
func (a *Agent) ForceLeaveOptions(node string, opts ForceLeaveOpts, q *QueryOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/force-leave/"+node)
	r.setQueryOptions(q)
	if opts.Prune {
		r.params.Set("prune", "1")
	}
	if opts.WAN {
		r.params.Set("wan", "1")
	}
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// ConnectAuthorize examines if a Connect service that has native Connect
// support can accept a connection from a client.
func (a *Agent) ConnectAuthorize(auth *AgentAuthorizeParams) (*AgentAuthorize, error) {
	r := a.c.newRequest(http.MethodPost, "/v1/agent/connect/authorize")
	r.obj = auth
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	var out AgentAuthorize
	if err := decodeBody(resp, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConnectCARoots returns the list of CA roots.
func (a *Agent) ConnectCARoots(q *QueryOptions) (*CARootList, *QueryMeta, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/connect/ca/roots")
	r.setQueryOptions(q)
	rtt, resp, err := a.c.doRequest(r)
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

	var out CARootList
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}

// ConnectCALeaf returns the leaf certificate of the service with the ID
// serviceID.
func (a *Agent) ConnectCALeaf(serviceID string, q *QueryOptions) (*LeafCert, *QueryMeta, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/connect/ca/leaf/"+serviceID)
	r.setQueryOptions(q)
	rtt, resp, err := a.c.doRequest(r)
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

	var out LeafCert
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}

// EnableServiceMaintenance starts the maintenance mode of the service with
// the ID serviceID.
func (a *Agent) EnableServiceMaintenance(serviceID, reason string) error {
	return a.EnableServiceMaintenanceOpts(serviceID, reason, nil)
}

// EnableServiceMaintenanceOpts is the same as EnableServiceMaintenance. It
// uses the query options q.
func (a *Agent) EnableServiceMaintenanceOpts(serviceID, reason string, q *QueryOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/service/maintenance/"+serviceID)
	r.setQueryOptions(q)
	r.params.Set("enable", "true")
	r.params.Set("reason", reason)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// DisableServiceMaintenance stops the maintenance mode of the service with
// the ID serviceID.
func (a *Agent) DisableServiceMaintenance(serviceID string) error {
	return a.DisableServiceMaintenanceOpts(serviceID, nil)
}

// DisableServiceMaintenanceOpts is the same as DisableServiceMaintenance. It
// uses the query options q.
func (a *Agent) DisableServiceMaintenanceOpts(serviceID string, q *QueryOptions) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/service/maintenance/"+serviceID)
	r.setQueryOptions(q)
	r.params.Set("enable", "false")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// EnableNodeMaintenance starts the maintenance mode of the node of the agent.
func (a *Agent) EnableNodeMaintenance(reason string) error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/maintenance")
	r.params.Set("enable", "true")
	r.params.Set("reason", reason)
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// DisableNodeMaintenance stops the maintenance mode of the node of the agent.
func (a *Agent) DisableNodeMaintenance() error {
	r := a.c.newRequest(http.MethodPut, "/v1/agent/maintenance")
	r.params.Set("enable", "false")
	_, resp, err := a.c.doRequest(r)
	if err != nil {
		return err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return err
	}
	return nil
}

// Monitor returns a channel that gets the log lines of the agent. Close
// stopCh to stop the log stream and the connection. When the stream ends, the
// channel gets an empty string. Then the caller must close stopCh.
func (a *Agent) Monitor(loglevel string, stopCh <-chan struct{}, q *QueryOptions) (chan string, error) {
	return a.monitor(loglevel, false, stopCh, q)
}

// MonitorJSON is the same as Monitor, but the log lines are in JSON.
func (a *Agent) MonitorJSON(loglevel string, stopCh <-chan struct{}, q *QueryOptions) (chan string, error) {
	return a.monitor(loglevel, true, stopCh, q)
}

// monitor starts the log stream of the agent. A goroutine sends the lines to
// the returned channel until stopCh closes.
func (a *Agent) monitor(loglevel string, logJSON bool, stopCh <-chan struct{}, q *QueryOptions) (chan string, error) {
	r := a.c.newRequest(http.MethodGet, "/v1/agent/monitor")
	r.setQueryOptions(q)
	if loglevel != "" {
		r.params.Add("loglevel", loglevel)
	}
	if logJSON {
		r.params.Set("logjson", "true")
	}
	// When stopCh closes, cancel stops the request. This also stops a read
	// that waits for the next line, and lets the goroutine close the body.
	ctx, cancel := context.WithCancel(q.Context())
	r.ctx = ctx
	_, resp, err := a.c.doRequest(r) //nolint:bodyclose // streamLogs closes the body.
	if err != nil {
		cancel()
		return nil, err
	}
	if err := requireOK(resp); err != nil {
		cancel()
		return nil, err
	}
	logCh := make(chan string, 64)
	go cancelOnStop(ctx, cancel, stopCh)
	go streamLogs(resp, logCh, stopCh, cancel)
	return logCh, nil
}

// cancelOnStop calls cancel when stopCh closes. It returns when stopCh closes
// or when ctx ends.
func cancelOnStop(ctx context.Context, cancel context.CancelFunc, stopCh <-chan struct{}) {
	select {
	case <-stopCh:
		cancel()
	case <-ctx.Done():
	}
}

// maxMonitorLine is the maximum length of one line of the log stream of
// Monitor.
const maxMonitorLine = 16 << 20

// streamLogs sends each line of the body of resp to logCh until stopCh
// closes. After the end of the stream, it sends empty strings. At the end, it
// closes logCh, calls cancel and closes the body.
func streamLogs(resp *http.Response, logCh chan<- string, stopCh <-chan struct{}, cancel context.CancelFunc) {
	defer closeResponseBody(resp)
	defer cancel()
	defer close(logCh)
	scanner := bufio.NewScanner(resp.Body)
	// The default limit of a scanner is 64 KiB. A longer line stops the scan,
	// and the caller then sees the end of the stream.
	scanner.Buffer(make([]byte, 0, bufio.MaxScanTokenSize), maxMonitorLine)
	// semscope: allow(NASA-P10-02) the loop runs until stopCh closes.
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		if !sendLog(logCh, stopCh, nextLogLine(scanner)) {
			return
		}
	}
}

// nextLogLine returns the next line of the log stream. It returns an empty
// string at the end of the stream. It changes an empty line to " ", because
// the empty string tells the caller that the stream ended.
func nextLogLine(scanner *bufio.Scanner) string {
	if !scanner.Scan() {
		return ""
	}
	if text := scanner.Text(); text != "" {
		return text
	}
	return " "
}

// sendLog sends line to logCh. It returns false if stopCh closes before the
// send.
func sendLog(logCh chan<- string, stopCh <-chan struct{}, line string) bool {
	select {
	case <-stopCh:
		return false
	case logCh <- line:
		return true
	}
}

// UpdateDefaultACLToken sets the `default` token of the agent. Refer to
// updateToken.
func (a *Agent) UpdateDefaultACLToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("default", token, q)
}

// UpdateAgentACLToken sets the `agent` token of the agent. Refer to
// updateToken.
func (a *Agent) UpdateAgentACLToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("agent", token, q)
}

// UpdateAgentRecoveryACLToken sets the `agent_recovery` token of the agent.
// Refer to updateToken.
func (a *Agent) UpdateAgentRecoveryACLToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("agent_recovery", token, q)
}

// UpdateReplicationACLToken sets the `replication` token of the agent. Refer
// to updateToken.
func (a *Agent) UpdateReplicationACLToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("replication", token, q)
}

// UpdateConfigFileRegistrationToken sets the
// `config_file_service_registration` token of the agent. Refer to
// updateToken.
func (a *Agent) UpdateConfigFileRegistrationToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("config_file_service_registration", token, q)
}

// UpdateDNSToken sets the `dns` token of the agent. The DNS server uses this
// token. When it is empty, the DNS server uses the `default` token. Refer to
// updateToken.
func (a *Agent) UpdateDNSToken(token string, q *WriteOptions) (*WriteMeta, error) {
	return a.updateToken("dns", token, q)
}

// updateToken sets one of the ACL tokens of an agent that runs. The agent can
// keep the tokens only in memory. In that case, set the tokens again after a
// restart of the agent.
func (a *Agent) updateToken(target, token string, q *WriteOptions) (*WriteMeta, error) {
	meta, _, err := a.updateTokenOnce(target, token, q)
	return meta, err
}

// updateTokenOnce sends one request to set the ACL token target. It also
// returns the HTTP status code.
func (a *Agent) updateTokenOnce(target, token string, q *WriteOptions) (*WriteMeta, int, error) {
	r := a.c.newRequest(http.MethodPut, fmt.Sprintf("/v1/agent/token/%s", target))
	r.setWriteOptions(q)
	r.obj = &AgentToken{Token: token}

	rtt, resp, err := a.c.doRequest(r)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	defer closeResponseBody(resp)
	wm := &WriteMeta{RequestTime: rtt}
	if err := requireOK(resp); err != nil {
		var statusE StatusError
		if errors.As(err, &statusE) {
			return wm, statusE.Code, statusE
		}
		return nil, 0, err
	}
	return wm, resp.StatusCode, nil
}
