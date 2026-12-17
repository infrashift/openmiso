// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// DiscoveryChain gives access to the `discovery-chain` endpoints.
type DiscoveryChain struct {
	c *Client
}

// DiscoveryChain returns a handle to the `discovery-chain` endpoints.
func (c *Client) DiscoveryChain() *DiscoveryChain {
	return &DiscoveryChain{c}
}

// Get returns the compiled discovery chain of the service name. If opts has
// an override, it sends a POST request with opts as the body. If not, it
// sends a GET request.
func (d *DiscoveryChain) Get(name string, opts *DiscoveryChainOptions, q *QueryOptions) (*DiscoveryChainResponse, *QueryMeta, error) {
	if name == "" {
		return nil, nil, errors.New("the name parameter must not be empty")
	}

	method := http.MethodGet
	if opts.requiresPOST() {
		method = http.MethodPost
	}

	r := d.c.newRequest(method, "/v1/discovery-chain/"+url.PathEscape(name))
	r.setQueryOptions(q)
	if opts != nil && opts.EvaluateInDatacenter != "" {
		r.params.Set("compile-dc", opts.EvaluateInDatacenter)
	}
	if method == http.MethodPost {
		r.obj = opts
	}
	rtt, resp, err := d.c.doRequest(r)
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

	var out DiscoveryChainResponse
	if err := decodeBody(resp, &out); err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}

// DiscoveryChainOptions contains the options of a discovery chain request.
type DiscoveryChainOptions struct {
	// EvaluateInDatacenter is the datacenter in which the server compiles
	// the chain.
	EvaluateInDatacenter string `json:"-"`

	// OverrideMeshGateway replaces the mesh gateway setting of each resolver
	// in the compiled chain.
	OverrideMeshGateway MeshGatewayConfig `json:",omitempty"`

	// OverrideProtocol replaces the final protocol of the chain.
	//
	// - If the chain is usually TCP and you give an L7 protocol here, the
	// chain does not include routers or splitters.
	//
	// - If the chain is usually L7 and you give TCP here, the chain does not
	// include routers or splitters.
	OverrideProtocol string `json:",omitempty"`

	// OverrideConnectTimeout replaces the ConnectTimeout setting of each
	// resolver in the compiled chain.
	OverrideConnectTimeout time.Duration `json:",omitempty"`
}

// requiresPOST returns true if o has an override. A request with an override
// must send o as the body of a POST request.
func (o *DiscoveryChainOptions) requiresPOST() bool {
	if o == nil {
		return false
	}
	return o.OverrideMeshGateway.Mode != "" ||
		o.OverrideProtocol != "" ||
		o.OverrideConnectTimeout != 0
}

// DiscoveryChainResponse is the response of a discovery chain request.
type DiscoveryChainResponse struct {
	Chain *CompiledDiscoveryChain
}

// CompiledDiscoveryChain is a discovery chain that the server compiled.
type CompiledDiscoveryChain struct {
	ServiceName string
	Namespace   string
	Datacenter  string

	// CustomizationHash is a unique hash of the data that changes the
	// compiled discovery chain, other than config entries and the name,
	// namespace and datacenter.
	//
	// If it is not empty, use it as a prefix or a suffix for each load
	// balancer data plane object that you make. This makes sure that the
	// customized and the usual versions do not use the same objects.
	CustomizationHash string

	// Default is true if no `service-resolver`, `service-splitter` or
	// `service-router` config entry changes this discovery chain.
	Default bool

	// Protocol is the protocol that all of the chain uses.
	Protocol string

	// ServiceMeta is the metadata from the `service-defaults` config entry of
	// the service ServiceName.
	ServiceMeta map[string]string

	// StartNode is the key of the first node in the Nodes map. Start at this
	// node when you go through the discovery chain.
	StartNode string

	// Nodes contains all the nodes of the chain. Its keys are unique names.
	// To go through the chain, start at StartNode.
	//
	// NOTE: Use the names only as keys. A name is the same only in one
	// compiled chain.
	Nodes map[string]*DiscoveryGraphNode

	// Targets contains all the targets that this chain uses.
	//
	// NOTE: Use the names only as keys. A name is the same only in one
	// compiled chain.
	Targets map[string]*DiscoveryTarget
}

// The node types of a discovery graph.
const (
	DiscoveryGraphNodeTypeRouter   = "router"
	DiscoveryGraphNodeTypeSplitter = "splitter"
	DiscoveryGraphNodeTypeResolver = "resolver"
)

// DiscoveryGraphNode is a single node in the compiled discovery chain.
type DiscoveryGraphNode struct {
	Type string
	Name string // This is not always a service.

	// Routes is for the type `router`.
	Routes []*DiscoveryRoute

	// Splits is for the type `splitter`.
	Splits []*DiscoverySplit

	// Resolver is for the type `resolver`.
	Resolver *DiscoveryResolver

	// LoadBalancer is for the types `resolver` and `splitter`.
	LoadBalancer *LoadBalancer `json:",omitempty"`
}

// DiscoveryRoute is the compiled form of ServiceRoute.
type DiscoveryRoute struct {
	Definition *ServiceRoute
	NextNode   string
}

// DiscoverySplit is the compiled form of ServiceSplit.
type DiscoverySplit struct {
	Weight   float32
	NextNode string
}

// DiscoveryResolver is the compiled form of ServiceResolverConfigEntry.
type DiscoveryResolver struct {
	Default        bool
	ConnectTimeout time.Duration
	Target         string
	Failover       *DiscoveryFailover
}

// MarshalJSON encodes ConnectTimeout as a duration text. It does not encode
// a zero ConnectTimeout.
func (r *DiscoveryResolver) MarshalJSON() ([]byte, error) {
	type Alias DiscoveryResolver
	exported := &struct {
		ConnectTimeout string `json:",omitempty"`
		*Alias
	}{
		ConnectTimeout: r.ConnectTimeout.String(),
		Alias:          (*Alias)(r),
	}
	if r.ConnectTimeout == 0 {
		exported.ConnectTimeout = ""
	}

	return json.Marshal(exported)
}

// UnmarshalJSON decodes ConnectTimeout from a duration text.
func (r *DiscoveryResolver) UnmarshalJSON(data []byte) error {
	type Alias DiscoveryResolver
	aux := &struct {
		ConnectTimeout string
		*Alias
	}{
		Alias: (*Alias)(r),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	var err error
	if aux.ConnectTimeout != "" {
		if r.ConnectTimeout, err = time.ParseDuration(aux.ConnectTimeout); err != nil {
			return err
		}
	}
	return nil
}

// DiscoveryFailover is the compiled form of ServiceResolverFailover.
type DiscoveryFailover struct {
	Targets []string
	Policy  ServiceResolverFailoverPolicy `json:",omitempty"`
}

// DiscoveryTarget contains all the inputs that discovery needs to use a
// resolver config entry for a catalog query. The query gives a list of service
// instances.
type DiscoveryTarget struct {
	ID string

	Service       string
	ServiceSubset string
	Namespace     string
	Datacenter    string

	MeshGateway    MeshGatewayConfig
	Subset         ServiceResolverSubset
	ConnectTimeout time.Duration
	External       bool
	SNI            string
	Name           string
}

// MarshalJSON encodes ConnectTimeout as a duration text, as DiscoveryResolver
// does.
func (t *DiscoveryTarget) MarshalJSON() ([]byte, error) {
	type Alias DiscoveryTarget
	exported := &struct {
		ConnectTimeout string `json:",omitempty"`
		*Alias
	}{
		ConnectTimeout: t.ConnectTimeout.String(),
		Alias:          (*Alias)(t),
	}
	if t.ConnectTimeout == 0 {
		exported.ConnectTimeout = ""
	}

	return json.Marshal(exported)
}

// UnmarshalJSON decodes ConnectTimeout from a duration text, as
// DiscoveryResolver does.
func (t *DiscoveryTarget) UnmarshalJSON(data []byte) error {
	type Alias DiscoveryTarget
	aux := &struct {
		ConnectTimeout string
		*Alias
	}{
		Alias: (*Alias)(t),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	var err error
	if aux.ConnectTimeout != "" {
		if t.ConnectTimeout, err = time.ParseDuration(aux.ConnectTimeout); err != nil {
			return err
		}
	}
	return nil
}
