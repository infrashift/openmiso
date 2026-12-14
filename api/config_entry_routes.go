// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// TCPRouteConfigEntry is the config entry of a TCP route.
type TCPRouteConfigEntry struct {
	// Kind is the kind of the config entry. Set it to api.TCPRoute.
	Kind string

	// Name is the name of the tcp-route service of this config entry. Use the
	// name of the service definition.
	Name string

	// Parents is a list of the gateways to which this route binds.
	Parents []ResourceReference
	// Services is a list of the TCP services to which this route sends
	// traffic. It must have one service or fewer.
	Services []TCPService

	Meta map[string]string `json:",omitempty"`

	// Status is the asynchronous status that a TCPRoute gives to the user.
	Status ConfigEntryStatus

	// CreateIndex is the Raft index at which the server made this entry. A
	// client can only read this field.
	CreateIndex uint64

	// ModifyIndex is the Raft index of the last change. The Check-And-Set
	// operations use it. You can also give it as the WaitIndex of the
	// QueryOptions to make a query that waits for a change.
	ModifyIndex uint64

	// Partition is the partition of the config entry. Partitions are a Consul
	// Enterprise feature.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the config entry. Namespaces are a Consul
	// Enterprise feature.
	Namespace string `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetKind() string { return TCPRoute }

// GetName implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetName() string { return a.Name }

// GetPartition implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetPartition() string { return a.Partition }

// GetNamespace implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetNamespace() string { return a.Namespace }

// GetMeta implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetMeta() map[string]string { return a.Meta }

// GetCreateIndex implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetCreateIndex() uint64 { return a.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (a *TCPRouteConfigEntry) GetModifyIndex() uint64 { return a.ModifyIndex }

// TCPService is a reference to a service of a TCPRoute.
type TCPService struct {
	Name string

	// Partition is the partition of the service. Partitions are a Consul
	// Enterprise feature.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the service. Namespaces are a Consul
	// Enterprise feature.
	Namespace string `json:",omitempty"`
}

// HTTPRouteConfigEntry manages the configuration of an HTTP route with the
// given name.
type HTTPRouteConfigEntry struct {
	// Kind is the kind of the config entry. Set it to api.HTTPRoute.
	Kind string

	// Name is the name of the http-route of this config entry.
	Name string

	// Parents is a list of the gateways to which this route binds.
	Parents []ResourceReference
	// Rules is a list of HTTP routing rules from which this route makes a
	// routing table.
	Rules []HTTPRouteRule
	// Hostnames are the hostnames for which this HTTPRoute replies to
	// requests.
	Hostnames []string

	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. A
	// client can only read this field.
	CreateIndex uint64

	// ModifyIndex is the Raft index of the last change. The Check-And-Set
	// operations use it. You can also give it as the WaitIndex of the
	// QueryOptions to make a query that waits for a change.
	ModifyIndex uint64

	// Partition is the partition of the config entry. Partitions are a Consul
	// Enterprise feature.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the config entry. Namespaces are a Consul
	// Enterprise feature.
	Namespace string `json:",omitempty"`

	// Status is the asynchronous status that an HTTPRoute gives to the user.
	Status ConfigEntryStatus
}

// GetKind implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetKind() string { return HTTPRoute }

// GetName implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetName() string { return r.Name }

// GetPartition implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetPartition() string { return r.Partition }

// GetNamespace implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetNamespace() string { return r.Namespace }

// GetMeta implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetMeta() map[string]string { return r.Meta }

// GetCreateIndex implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetCreateIndex() uint64 { return r.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (r *HTTPRouteConfigEntry) GetModifyIndex() uint64 { return r.ModifyIndex }

// HTTPMatch specifies the criteria that tell if the route sends a request to
// a given set of services.
type HTTPMatch struct {
	Headers []HTTPHeaderMatch
	Method  HTTPMatchMethod
	Path    HTTPPathMatch
	Query   []HTTPQueryMatch
}

// HTTPMatchMethod specifies the HTTP verb that a request must have to match.
type HTTPMatchMethod string

// The HTTPMatchMethod values. HTTPMatchMethodAll matches each HTTP verb.
const (
	HTTPMatchMethodAll     HTTPMatchMethod = ""
	HTTPMatchMethodConnect HTTPMatchMethod = "CONNECT"
	HTTPMatchMethodDelete  HTTPMatchMethod = "DELETE"
	HTTPMatchMethodGet     HTTPMatchMethod = "GET"
	HTTPMatchMethodHead    HTTPMatchMethod = "HEAD"
	HTTPMatchMethodOptions HTTPMatchMethod = "OPTIONS"
	HTTPMatchMethodPatch   HTTPMatchMethod = "PATCH"
	HTTPMatchMethodPost    HTTPMatchMethod = "POST"
	HTTPMatchMethodPut     HTTPMatchMethod = "PUT"
	HTTPMatchMethodTrace   HTTPMatchMethod = "TRACE"
)

// HTTPHeaderMatchType specifies how the route applies the header criteria to
// a request.
type HTTPHeaderMatchType string

// The HTTPHeaderMatchType values.
const (
	HTTPHeaderMatchExact             HTTPHeaderMatchType = "exact"
	HTTPHeaderMatchPrefix            HTTPHeaderMatchType = "prefix"
	HTTPHeaderMatchPresent           HTTPHeaderMatchType = "present"
	HTTPHeaderMatchRegularExpression HTTPHeaderMatchType = "regex"
	HTTPHeaderMatchSuffix            HTTPHeaderMatchType = "suffix"
)

// HTTPHeaderMatch specifies how the route compares the headers of a request.
type HTTPHeaderMatch struct {
	Match HTTPHeaderMatchType
	Name  string
	Value string
}

// HTTPPathMatchType specifies how the route applies the path criteria to a
// request.
type HTTPPathMatchType string

// The HTTPPathMatchType values.
const (
	HTTPPathMatchExact             HTTPPathMatchType = "exact"
	HTTPPathMatchPrefix            HTTPPathMatchType = "prefix"
	HTTPPathMatchRegularExpression HTTPPathMatchType = "regex"
)

// HTTPPathMatch specifies how the route compares the path of a request.
type HTTPPathMatch struct {
	Match HTTPPathMatchType
	Value string
}

// HTTPQueryMatchType specifies how the route applies the query criteria to a
// request.
type HTTPQueryMatchType string

// The HTTPQueryMatchType values.
const (
	HTTPQueryMatchExact             HTTPQueryMatchType = "exact"
	HTTPQueryMatchPresent           HTTPQueryMatchType = "present"
	HTTPQueryMatchRegularExpression HTTPQueryMatchType = "regex"
)

// HTTPQueryMatch specifies how the route compares the query parameters of a
// request.
type HTTPQueryMatch struct {
	Match HTTPQueryMatchType
	Name  string
	Value string
}

// HTTPFilters specifies a list of filters that change a request before the
// route sends it to an upstream.
type HTTPFilters struct {
	Headers    []HTTPHeaderFilter
	URLRewrite *URLRewrite
}

// HTTPHeaderFilter specifies how the route changes the HTTP headers.
type HTTPHeaderFilter struct {
	Add    map[string]string
	Remove []string
	Set    map[string]string
}

// URLRewrite specifies how the route changes the URL of a request.
type URLRewrite struct {
	Path string
}

// HTTPRouteRule specifies the routing rules that select the upstream service
// of an HTTP request.
type HTTPRouteRule struct {
	// Filters is a list of HTTP filters that change a request before the route
	// sends it to the upstream service.
	Filters HTTPFilters
	// Matches specifies the match criteria of the routing table. If a request
	// matches the given HTTPMatch configuration, the route sends the traffic to
	// the services in the Services field.
	Matches []HTTPMatch
	// Services is a list of the HTTP services to which the route sends a
	// request that matches the rules in the Matches field.
	Services []HTTPService
}

// HTTPService is a reference to a service of HTTP routing rules.
type HTTPService struct {
	Name string
	// Weight is an arbitrary integer. The route uses it to calculate how much
	// traffic it sends to the given service.
	Weight int
	// Filters is a list of HTTP filters that change a request before the route
	// sends it to the upstream service.
	Filters HTTPFilters

	// Partition is the partition of the service. Partitions are a Consul
	// Enterprise feature.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the service. Namespaces are a Consul
	// Enterprise feature.
	Namespace string `json:",omitempty"`
}
