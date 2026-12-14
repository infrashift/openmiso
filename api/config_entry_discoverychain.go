// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"time"

	"github.com/hashicorp/go-multierror"
)

// ServiceRouterConfigEntry is the config entry of a service router.
type ServiceRouterConfigEntry struct {
	Kind      string
	Name      string
	Partition string `json:",omitempty"`
	Namespace string `json:",omitempty"`

	Routes []ServiceRoute `json:",omitempty"`

	Meta        map[string]string `json:",omitempty"`
	CreateIndex uint64
	ModifyIndex uint64
}

// GetKind implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetKind() string { return e.Kind }

// GetName implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetName() string { return e.Name }

// GetPartition implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetNamespace() string { return e.Namespace }

// GetMeta implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *ServiceRouterConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// ServiceRoute is one route of a service router. It has a match and a
// destination.
type ServiceRoute struct {
	Match       *ServiceRouteMatch       `json:",omitempty"`
	Destination *ServiceRouteDestination `json:",omitempty"`
}

// ServiceRouteMatch is the match of a service route.
type ServiceRouteMatch struct {
	HTTP *ServiceRouteHTTPMatch `json:",omitempty"`
}

// ServiceRouteHTTPMatch is the HTTP match of a service route.
type ServiceRouteHTTPMatch struct {
	PathExact  string `json:",omitempty" alias:"path_exact"`
	PathPrefix string `json:",omitempty" alias:"path_prefix"`
	PathRegex  string `json:",omitempty" alias:"path_regex"`

	Header     []ServiceRouteHTTPMatchHeader     `json:",omitempty"`
	QueryParam []ServiceRouteHTTPMatchQueryParam `json:",omitempty" alias:"query_param"`
	Methods    []string                          `json:",omitempty"`
}

// ServiceRouteHTTPMatchHeader is the match of one HTTP header.
type ServiceRouteHTTPMatchHeader struct {
	Name    string
	Present bool   `json:",omitempty"`
	Exact   string `json:",omitempty"`
	Prefix  string `json:",omitempty"`
	Suffix  string `json:",omitempty"`
	Regex   string `json:",omitempty"`
	Invert  bool   `json:",omitempty"`
}

// ServiceRouteHTTPMatchQueryParam is the match of one query parameter.
type ServiceRouteHTTPMatchQueryParam struct {
	Name    string
	Present bool   `json:",omitempty"`
	Exact   string `json:",omitempty"`
	Regex   string `json:",omitempty"`
}

// ServiceRouteDestination is the destination of a service route.
type ServiceRouteDestination struct {
	Service               string               `json:",omitempty"`
	ServiceSubset         string               `json:",omitempty" alias:"service_subset"`
	Namespace             string               `json:",omitempty"`
	Partition             string               `json:",omitempty"`
	PrefixRewrite         string               `json:",omitempty" alias:"prefix_rewrite"`
	RequestTimeout        time.Duration        `json:",omitempty" alias:"request_timeout"`
	IdleTimeout           time.Duration        `json:",omitempty" alias:"idle_timeout"`
	NumRetries            uint32               `json:",omitempty" alias:"num_retries"`
	RetryOnConnectFailure bool                 `json:",omitempty" alias:"retry_on_connect_failure"`
	RetryOnStatusCodes    []uint32             `json:",omitempty" alias:"retry_on_status_codes"`
	RetryOn               []string             `json:",omitempty" alias:"retry_on"`
	RequestHeaders        *HTTPHeaderModifiers `json:",omitempty" alias:"request_headers"`
	ResponseHeaders       *HTTPHeaderModifiers `json:",omitempty" alias:"response_headers"`
}

// MarshalJSON encodes the destination as JSON. It writes each timeout as a
// duration string and leaves out a timeout of zero.
func (e *ServiceRouteDestination) MarshalJSON() ([]byte, error) {
	type Alias ServiceRouteDestination
	exported := &struct {
		RequestTimeout string `json:",omitempty"`
		IdleTimeout    string `json:",omitempty"`
		*Alias
	}{
		RequestTimeout: e.RequestTimeout.String(),
		IdleTimeout:    e.IdleTimeout.String(),
		Alias:          (*Alias)(e),
	}
	if e.RequestTimeout == 0 {
		exported.RequestTimeout = ""
	}
	if e.IdleTimeout == 0 {
		exported.IdleTimeout = ""
	}

	return json.Marshal(exported)
}

// UnmarshalJSON decodes the destination from JSON. It reads each timeout as a
// duration string.
func (e *ServiceRouteDestination) UnmarshalJSON(data []byte) error {
	type Alias ServiceRouteDestination
	aux := &struct {
		RequestTimeout string
		IdleTimeout    string
		*Alias
	}{
		Alias: (*Alias)(e),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	var err error
	if aux.RequestTimeout != "" {
		if e.RequestTimeout, err = time.ParseDuration(aux.RequestTimeout); err != nil {
			return err
		}
	}
	if aux.IdleTimeout != "" {
		if e.IdleTimeout, err = time.ParseDuration(aux.IdleTimeout); err != nil {
			return err
		}
	}
	return nil
}

// ServiceSplitterConfigEntry is the config entry of a service splitter.
type ServiceSplitterConfigEntry struct {
	Kind      string
	Name      string
	Partition string `json:",omitempty"`
	Namespace string `json:",omitempty"`

	Splits []ServiceSplit `json:",omitempty"`

	Meta        map[string]string `json:",omitempty"`
	CreateIndex uint64
	ModifyIndex uint64
}

// GetKind implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetKind() string { return e.Kind }

// GetName implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetName() string { return e.Name }

// GetPartition implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetNamespace() string { return e.Namespace }

// GetMeta implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *ServiceSplitterConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// ServiceSplit is one part of the traffic of a service splitter. It has a
// weight and a target service.
type ServiceSplit struct {
	Weight          float32
	Service         string               `json:",omitempty"`
	ServiceSubset   string               `json:",omitempty" alias:"service_subset"`
	Namespace       string               `json:",omitempty"`
	Partition       string               `json:",omitempty"`
	RequestHeaders  *HTTPHeaderModifiers `json:",omitempty" alias:"request_headers"`
	ResponseHeaders *HTTPHeaderModifiers `json:",omitempty" alias:"response_headers"`
}

// ServiceResolverConfigEntry is the config entry of a service resolver.
type ServiceResolverConfigEntry struct {
	Kind      string
	Name      string
	Partition string `json:",omitempty"`
	Namespace string `json:",omitempty"`

	DefaultSubset  string                             `json:",omitempty" alias:"default_subset"`
	Subsets        map[string]ServiceResolverSubset   `json:",omitempty"`
	Redirect       *ServiceResolverRedirect           `json:",omitempty"`
	Failover       map[string]ServiceResolverFailover `json:",omitempty"`
	ConnectTimeout time.Duration                      `json:",omitempty" alias:"connect_timeout"`
	RequestTimeout time.Duration                      `json:",omitempty" alias:"request_timeout"`

	// PrioritizeByLocality controls if the locality of the services in the
	// local partition sets the priority of the connections.
	PrioritizeByLocality *ServiceResolverPrioritizeByLocality `json:",omitempty" alias:"prioritize_by_locality"`

	// LoadBalancer sets the load balancer policy and configuration for the
	// services that send requests to this upstream service.
	LoadBalancer *LoadBalancer `json:",omitempty" alias:"load_balancer"`

	Meta        map[string]string `json:",omitempty"`
	CreateIndex uint64
	ModifyIndex uint64
}

// MarshalJSON encodes the entry as JSON. It writes each timeout as a duration
// string and leaves out a timeout of zero.
func (e *ServiceResolverConfigEntry) MarshalJSON() ([]byte, error) {
	type Alias ServiceResolverConfigEntry
	exported := &struct {
		ConnectTimeout string `json:",omitempty"`
		RequestTimeout string `json:",omitempty"`
		*Alias
	}{
		ConnectTimeout: e.ConnectTimeout.String(),
		RequestTimeout: e.RequestTimeout.String(),
		Alias:          (*Alias)(e),
	}
	if e.ConnectTimeout == 0 {
		exported.ConnectTimeout = ""
	}
	if e.RequestTimeout == 0 {
		exported.RequestTimeout = ""
	}

	return json.Marshal(exported)
}

// UnmarshalJSON decodes the entry from JSON. It reads each timeout as a
// duration string. It returns all the errors of the timeouts together.
func (e *ServiceResolverConfigEntry) UnmarshalJSON(data []byte) error {
	type Alias ServiceResolverConfigEntry
	aux := &struct {
		ConnectTimeout string
		RequestTimeout string
		*Alias
	}{
		Alias: (*Alias)(e),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	var err error
	var merr *multierror.Error
	if aux.ConnectTimeout != "" {
		if e.ConnectTimeout, err = time.ParseDuration(aux.ConnectTimeout); err != nil {
			merr = multierror.Append(merr, err)
		}
	}
	if aux.RequestTimeout != "" {
		if e.RequestTimeout, err = time.ParseDuration(aux.RequestTimeout); err != nil {
			merr = multierror.Append(merr, err)
		}
	}
	return merr.ErrorOrNil()
}

// GetKind implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetKind() string { return e.Kind }

// GetName implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetName() string { return e.Name }

// GetPartition implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetNamespace() string { return e.Namespace }

// GetMeta implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *ServiceResolverConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// ServiceResolverSubset is a named subset of the instances of a service. A
// filter on the instances defines the subset.
type ServiceResolverSubset struct {
	Filter      string `json:",omitempty"`
	OnlyPassing bool   `json:",omitempty" alias:"only_passing"`
}

// ServiceResolverRedirect is the redirect target of a service resolver.
type ServiceResolverRedirect struct {
	Service       string `json:",omitempty"`
	ServiceSubset string `json:",omitempty" alias:"service_subset"`
	Namespace     string `json:",omitempty"`
	Partition     string `json:",omitempty"`
	Datacenter    string `json:",omitempty"`
	Peer          string `json:",omitempty"`
	SamenessGroup string `json:",omitempty" alias:"sameness_group"`
}

// ServiceResolverFailover is the failover configuration of a service
// resolver.
type ServiceResolverFailover struct {
	Service       string `json:",omitempty"`
	ServiceSubset string `json:",omitempty" alias:"service_subset"`
	// The failover cannot refer to other partitions.
	Namespace     string                          `json:",omitempty"`
	Datacenters   []string                        `json:",omitempty"`
	Targets       []ServiceResolverFailoverTarget `json:",omitempty"`
	Policy        *ServiceResolverFailoverPolicy  `json:",omitempty"`
	SamenessGroup string                          `json:",omitempty" alias:"sameness_group"`
}

// ServiceResolverFailoverTarget is one failover target of a service resolver.
type ServiceResolverFailoverTarget struct {
	Service       string `json:",omitempty"`
	ServiceSubset string `json:",omitempty" alias:"service_subset"`
	Partition     string `json:",omitempty"`
	Namespace     string `json:",omitempty"`
	Datacenter    string `json:",omitempty"`
	Peer          string `json:",omitempty"`
}

// ServiceResolverFailoverPolicy is the failover policy of a service resolver.
type ServiceResolverFailoverPolicy struct {
	// Mode is the type of failover. The valid values are `sequential`, `""`
	// (the same as `sequential`) and `order-by-locality`.
	Mode    string   `json:",omitempty"`
	Regions []string `json:",omitempty"`
}

// ServiceResolverPrioritizeByLocality is the configuration of the locality
// priority of a service resolver.
type ServiceResolverPrioritizeByLocality struct {
	// Mode is the type of priority that applies when the resolver selects
	// nodes in the local partition. The valid values are `""` (the default,
	// `none`), `none` and `failover`.
	Mode string `json:",omitempty"`
}

// LoadBalancer sets the load balancer policy and configuration for the
// services that send requests to this upstream service.
type LoadBalancer struct {
	// Policy is the load balancer policy that selects a host.
	Policy string `json:",omitempty"`

	// RingHashConfig contains the configuration of the `ring_hash` policy
	// type.
	RingHashConfig *RingHashConfig `json:",omitempty" alias:"ring_hash_config"`

	// LeastRequestConfig contains the configuration of the `least_request`
	// policy type.
	LeastRequestConfig *LeastRequestConfig `json:",omitempty" alias:"least_request_config"`

	// HashPolicies is a list of hash policies for the hash load balancer
	// algorithms. The proxy evaluates each hash policy and combines the
	// results, so two identical lists give the same hash. If there is no hash
	// policy, or no hash policy gives a hash, the proxy selects a random
	// backend host.
	HashPolicies []HashPolicy `json:",omitempty" alias:"hash_policies"`
}

// RingHashConfig contains the configuration of the `ring_hash` policy type.
type RingHashConfig struct {
	// MinimumRingSize sets the minimum number of entries in the hash ring.
	MinimumRingSize uint64 `json:",omitempty" alias:"minimum_ring_size"`

	// MaximumRingSize sets the maximum number of entries in the hash ring.
	MaximumRingSize uint64 `json:",omitempty" alias:"maximum_ring_size"`
}

// LeastRequestConfig contains the configuration of the `least_request` policy
// type.
type LeastRequestConfig struct {
	// ChoiceCount is the number of random healthy hosts from which the proxy
	// selects the host with the fewest requests.
	ChoiceCount uint32 `json:",omitempty" alias:"choice_count"`
}

// HashPolicy defines the attributes that a hash load balancer algorithm
// hashes.
type HashPolicy struct {
	// Field is the attribute type to hash. It must be `header`, `cookie` or
	// `query_parameter`. Do not set it together with SourceIP.
	Field string `json:",omitempty"`

	// FieldValue is the value to hash, for example the header name, the cookie
	// name or the URL query parameter name. Do not set it together with
	// SourceIP.
	FieldValue string `json:",omitempty" alias:"field_value"`

	// CookieConfig contains the configuration of the `cookie` hash policy
	// type.
	CookieConfig *CookieConfig `json:",omitempty" alias:"cookie_config"`

	// SourceIP tells the proxy to hash the source IP and not a field and a
	// field value. Do not set it together with Field or FieldValue.
	SourceIP bool `json:",omitempty" alias:"source_ip"`

	// Terminal tells the proxy to stop when it has a hash and there are many
	// hash policies. If the proxy gets a hash when it evaluates a Terminal policy,
	// it uses that hash and ignores the hash policies that follow.
	Terminal bool `json:",omitempty"`
}

// CookieConfig contains the configuration of the `cookie` hash policy type.
// With it, Envoy makes a cookie for a client on the first request of the
// client.
type CookieConfig struct {
	// Session makes a session cookie with no expiration.
	Session bool `json:",omitempty"`

	// TTL is the time to live of the cookies that Envoy makes. Do not set it
	// for session cookies.
	TTL time.Duration `json:",omitempty"`

	// Path is the path of the cookie.
	Path string `json:",omitempty"`
}

// HTTPHeaderModifiers is a set of rules for the HTTP header changes that a
// proxy makes to a request that goes through it. The rules apply to request
// headers or to response headers, as the context tells.
type HTTPHeaderModifiers struct {
	// Add is a set of name and value pairs that the proxy appends to the
	// request or response. If a header with the same name exists, the proxy
	// keeps it, so the header can occur two times.
	Add map[string]string `json:",omitempty"`

	// Set is a set of name and value pairs that the proxy adds to the request
	// or response. They replace the values of a header with the same name.
	Set map[string]string `json:",omitempty"`

	// Remove is the set of header names that the proxy removes from the request
	// or response.
	Remove []string `json:",omitempty"`
}
