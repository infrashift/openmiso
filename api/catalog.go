// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"net"
	"net/http"
	"strconv"
)

// Weights holds the DNS weights of a service for each health status.
type Weights struct {
	Passing int
	Warning int
}

// Node is a node in the catalog.
type Node struct {
	ID              string
	Node            string
	Address         string
	Datacenter      string
	TaggedAddresses map[string]string
	Meta            map[string]string
	CreateIndex     uint64
	ModifyIndex     uint64
	Partition       string    `json:",omitempty"`
	PeerName        string    `json:",omitempty"`
	Locality        *Locality `json:",omitempty"`
}

// ServiceAddress is an address and a port of a service.
type ServiceAddress struct {
	Address string
	Port    int
}

// CatalogService is a service instance in the catalog, with the data of its
// node.
type CatalogService struct {
	ID                       string
	Node                     string
	Address                  string
	Datacenter               string
	TaggedAddresses          map[string]string
	NodeMeta                 map[string]string
	ServiceID                string
	ServiceName              string
	ServiceAddress           string
	ServiceTaggedAddresses   map[string]ServiceAddress
	ServiceTags              []string
	ServiceMeta              map[string]string
	ServicePort              int
	ServiceWeights           Weights
	ServiceEnableTagOverride bool
	ServiceProxy             *AgentServiceConnectProxyConfig
	ServiceLocality          *Locality `json:",omitempty"`
	CreateIndex              uint64
	Checks                   HealthChecks
	ModifyIndex              uint64
	Namespace                string `json:",omitempty"`
	Partition                string `json:",omitempty"`
}

// CatalogNode is a node with a map of its services.
type CatalogNode struct {
	Node     *Node
	Services map[string]*AgentService
}

// CatalogNodeServiceList is a node with a list of its services.
type CatalogNodeServiceList struct {
	Node     *Node
	Services []*AgentService
}

// CatalogRegistration is the request body of Catalog.Register.
type CatalogRegistration struct {
	ID              string
	Node            string
	Address         string
	TaggedAddresses map[string]string
	NodeMeta        map[string]string
	Datacenter      string
	Service         *AgentService
	Check           *AgentCheck
	Checks          HealthChecks
	SkipNodeUpdate  bool
	Partition       string    `json:",omitempty"`
	Locality        *Locality `json:",omitempty"`
}

// CatalogDeregistration is the request body of Catalog.Deregister. If
// ServiceID and CheckID are empty, Deregister removes the node.
type CatalogDeregistration struct {
	Node       string
	Address    string `json:",omitempty"` // Obsolete.
	Datacenter string
	ServiceID  string
	CheckID    string
	Namespace  string `json:",omitempty"`
	Partition  string `json:",omitempty"`
}

// CompoundServiceName is a service name with its namespace and partition.
type CompoundServiceName struct {
	Name string

	// Namespace is the namespace of the service. Only Consul Enterprise has
	// namespaces.
	Namespace string `json:",omitempty"`
	// Partition is the partition of the service. Only Consul Enterprise has
	// partitions.
	Partition string `json:",omitempty"`
}

// GatewayService links a gateway to a service. It also holds the gateway
// configuration of the service, for example the port and the protocol of an
// ingress listener.
type GatewayService struct {
	Gateway      CompoundServiceName
	Service      CompoundServiceName
	GatewayKind  ServiceKind
	Port         int      `json:",omitempty"`
	Protocol     string   `json:",omitempty"`
	Hosts        []string `json:",omitempty"`
	CAFile       string   `json:",omitempty"`
	CertFile     string   `json:",omitempty"`
	KeyFile      string   `json:",omitempty"`
	SNI          string   `json:",omitempty"`
	FromWildcard bool     `json:",omitempty"`
}

// Catalog gives access to the catalog endpoints.
type Catalog struct {
	c *Client
}

// Catalog returns a handle to the catalog endpoints.
func (c *Client) Catalog() *Catalog {
	return &Catalog{c}
}

// Register adds the node, service and checks of reg to the catalog.
func (c *Catalog) Register(reg *CatalogRegistration, q *WriteOptions) (*WriteMeta, error) {
	return c.c.write("/v1/catalog/register", reg, nil, q)
}

// Deregister removes the node, service or check of dereg from the catalog.
func (c *Catalog) Deregister(dereg *CatalogDeregistration, q *WriteOptions) (*WriteMeta, error) {
	return c.c.write("/v1/catalog/deregister", dereg, nil, q)
}

// Datacenters returns the names of all the known datacenters.
func (c *Catalog) Datacenters() ([]string, error) {
	var out []string
	if _, err := c.c.query("/v1/catalog/datacenters", &out, nil); err != nil {
		return nil, err
	}
	return out, nil
}

// Nodes returns all the known nodes.
func (c *Catalog) Nodes(q *QueryOptions) ([]*Node, *QueryMeta, error) {
	var out []*Node
	qm, err := c.c.query("/v1/catalog/nodes", &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// Services returns all the known services, each with its tags.
func (c *Catalog) Services(q *QueryOptions) (map[string][]string, *QueryMeta, error) {
	var out map[string][]string
	qm, err := c.c.query("/v1/catalog/services", &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// Service returns the catalog entries of the service. If tag is not empty,
// it returns only the entries that have the tag.
func (c *Catalog) Service(service, tag string, q *QueryOptions) ([]*CatalogService, *QueryMeta, error) {
	return c.service(service, singleTag(tag), q, false)
}

// ServiceMultipleTags is like Service, but it returns only the entries that
// have all the tags.
func (c *Catalog) ServiceMultipleTags(service string, tags []string, q *QueryOptions) ([]*CatalogService, *QueryMeta, error) {
	return c.service(service, tags, q, false)
}

// Connect returns the catalog entries of the Connect-enabled instances of the
// service. If tag is not empty, it returns only the entries that have the tag.
func (c *Catalog) Connect(service, tag string, q *QueryOptions) ([]*CatalogService, *QueryMeta, error) {
	return c.service(service, singleTag(tag), q, true)
}

// ConnectMultipleTags is like Connect, but it returns only the entries that
// have all the tags.
func (c *Catalog) ConnectMultipleTags(service string, tags []string, q *QueryOptions) ([]*CatalogService, *QueryMeta, error) {
	return c.service(service, tags, q, true)
}

// singleTag returns a list with tag, or nil if tag is empty.
func singleTag(tag string) []string {
	if tag == "" {
		return nil
	}
	return []string{tag}
}

// service returns the catalog entries of the service that have all the tags.
// If connect is true, it uses the Connect endpoint.
func (c *Catalog) service(service string, tags []string, q *QueryOptions, connect bool) ([]*CatalogService, *QueryMeta, error) {
	path := "/v1/catalog/service/" + service
	if connect {
		path = "/v1/catalog/connect/" + service
	}
	r := c.c.newRequest(http.MethodGet, path)
	r.setQueryOptions(q)
	for _, tag := range tags {
		r.params.Add("tag", tag)
	}
	rtt, resp, err := c.c.doRequest(r)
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

	var out []*CatalogService
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// Node returns the node and a map of its services. The key of the map is
// the service ID.
func (c *Catalog) Node(node string, q *QueryOptions) (*CatalogNode, *QueryMeta, error) {
	var out *CatalogNode
	qm, err := c.c.query("/v1/catalog/node/"+node, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// NodeServiceList is like Node, but it returns a list of the services, not a
// map. So the namespace in the QueryOptions can be the wildcard `*`.
func (c *Catalog) NodeServiceList(node string, q *QueryOptions) (*CatalogNodeServiceList, *QueryMeta, error) {
	var out *CatalogNodeServiceList
	qm, err := c.c.query("/v1/catalog/node-services/"+node, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// GatewayServices returns the services that the ingress gateway or the
// terminating gateway links to.
func (c *Catalog) GatewayServices(gateway string, q *QueryOptions) ([]*GatewayService, *QueryMeta, error) {
	var out []*GatewayService
	qm, err := c.c.query("/v1/catalog/gateway-services/"+gateway, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return out, qm, nil
}

// ParseServiceAddr parses a `host:port` text into a ServiceAddress. If the
// port is not a number, the port of the result is 0 and the error is not nil.
func ParseServiceAddr(addrPort string) (ServiceAddress, error) {
	port := 0
	host, portStr, err := net.SplitHostPort(addrPort)
	if err == nil {
		port, err = strconv.Atoi(portStr)
	}
	return ServiceAddress{Address: host, Port: port}, err
}
