// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// IngressGatewayConfigEntry manages the configuration of an ingress service
// with the given name.
type IngressGatewayConfigEntry struct {
	// Kind is the kind of the config entry. Set it to api.IngressGateway.
	Kind string

	// Name is the name of the ingress gateway service of this config entry.
	// Use the name of the service definition.
	Name string

	// Partition is the partition of the IngressGateway. Partitions are a
	// Consul Enterprise feature.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the IngressGateway. Namespaces are a
	// Consul Enterprise feature.
	Namespace string `json:",omitempty"`

	// TLS holds the TLS configuration for this gateway.
	TLS GatewayTLSConfig

	// Listeners declares the ports on which the ingress gateway listens, and
	// the services of those ports.
	Listeners []IngressListener

	Meta map[string]string `json:",omitempty"`

	// Defaults is the default configuration of all upstream services.
	Defaults *IngressServiceConfig `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. A
	// client can only read this field.
	CreateIndex uint64

	// ModifyIndex is the Raft index of the last change. The Check-And-Set
	// operations use it. You can also give it as the WaitIndex of the
	// QueryOptions to make a query that waits for a change.
	ModifyIndex uint64
}

// IngressServiceConfig is the default configuration of the upstream services
// of an ingress gateway.
type IngressServiceConfig struct {
	MaxConnections        *uint32
	MaxPendingRequests    *uint32
	MaxConcurrentRequests *uint32

	// PassiveHealthCheck sets how the proxy monitors the upstream proxy
	// instances, to remove them from the load balancer pool.
	PassiveHealthCheck *PassiveHealthCheck `json:",omitempty" alias:"passive_health_check"`
}

// GatewayTLSConfig is the TLS configuration of a gateway.
type GatewayTLSConfig struct {
	// Enabled tells the gateway service to use TLS.
	Enabled bool

	// SDS lets an SDS service give the TLS certificate.
	SDS *GatewayTLSSDSConfig `json:",omitempty"`

	TLSMinVersion string `json:",omitempty" alias:"tls_min_version"`
	TLSMaxVersion string `json:",omitempty" alias:"tls_max_version"`

	// CipherSuites is the subset of cipher suites that the gateway permits.
	// It applies only to connections that use TLS 1.2 or earlier.
	CipherSuites []string `json:",omitempty" alias:"cipher_suites"`
}

// GatewayServiceTLSConfig is the TLS configuration of a gateway service.
type GatewayServiceTLSConfig struct {
	// SDS lets an SDS service give the TLS certificate.
	SDS *GatewayTLSSDSConfig `json:",omitempty"`
}

// GatewayTLSSDSConfig is the SDS cluster and resource that give a TLS
// certificate.
type GatewayTLSSDSConfig struct {
	ClusterName  string `json:",omitempty" alias:"cluster_name"`
	CertResource string `json:",omitempty" alias:"cert_resource"`
}

// IngressListener manages the configuration for a listener on a specific port.
type IngressListener struct {
	// Port declares the port on which the ingress gateway listens for traffic.
	Port int

	// Protocol declares the type of traffic that this listener gets. As the
	// protocol permits, a listener can put many services on a single port,
	// or can give more discovery chain features. The supported values are
	// `tcp`, `http`, `http2` and `grpc`.
	Protocol string

	// Services declares the set of services to which the listener forwards
	// traffic.
	//
	// A `tcp` listener permits only a single service. An `http` listener
	// permits many services.
	Services []IngressService

	// TLS lets you set a TLS configuration for each listener.
	TLS *GatewayTLSConfig `json:",omitempty"`
}

// IngressService manages the configuration of the services that get ingress
// traffic.
type IngressService struct {
	// Name declares the service to which the listener forwards the traffic.
	//
	// It is a specific service or the wildcard specifier, `*`. With the
	// wildcard specifier, the listener must use the `http` protocol, and the
	// listener forwards traffic to all services.
	//
	// You can put a name on many listeners. Then each of the listeners
	// exposes the service.
	Name string

	// Hosts is a list of the hostnames of this service on the defined
	// listener. Only layer 7 protocols permit it. The listener sends traffic
	// to the service when the Host header of the HTTP request matches.
	//
	// If a service has a host and also has a wildcard specifier, the host
	// replaces the `<service-name>.*` domain of the wildcard specifier for that
	// listener.
	//
	// Do not set it with the wildcard specifier, `*`, or with a `tcp`
	// listener.
	Hosts []string

	// Namespace is the namespace of the service. Namespaces are a Consul
	// Enterprise feature.
	Namespace string `json:",omitempty"`

	// Partition is the partition of the service. Partitions are a Consul
	// Enterprise feature.
	Partition string `json:",omitempty"`

	// TLS lets you set a TLS configuration for each service.
	TLS *GatewayServiceTLSConfig `json:",omitempty"`

	// RequestHeaders and ResponseHeaders let you configure changes to the
	// HTTP headers.
	RequestHeaders  *HTTPHeaderModifiers `json:",omitempty" alias:"request_headers"`
	ResponseHeaders *HTTPHeaderModifiers `json:",omitempty" alias:"response_headers"`

	MaxConnections        *uint32 `json:",omitempty" alias:"max_connections"`
	MaxPendingRequests    *uint32 `json:",omitempty" alias:"max_pending_requests"`
	MaxConcurrentRequests *uint32 `json:",omitempty" alias:"max_concurrent_requests"`

	// PassiveHealthCheck sets how the proxy monitors the upstream proxy
	// instances, to remove them from the load balancer pool.
	PassiveHealthCheck *PassiveHealthCheck `json:",omitempty" alias:"passive_health_check"`
}

// GetKind implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetKind() string { return i.Kind }

// GetName implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetName() string { return i.Name }

// GetPartition implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetPartition() string { return i.Partition }

// GetNamespace implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetNamespace() string { return i.Namespace }

// GetMeta implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetMeta() map[string]string { return i.Meta }

// GetCreateIndex implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetCreateIndex() uint64 { return i.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (i *IngressGatewayConfigEntry) GetModifyIndex() uint64 { return i.ModifyIndex }

// TerminatingGatewayConfigEntry manages the configuration of a terminating
// gateway with the given name.
type TerminatingGatewayConfigEntry struct {
	// Kind is the kind of the config entry. Set it to api.TerminatingGateway.
	Kind string

	// Name is the name of the terminating gateway service of this config
	// entry. Use the name of the service definition.
	Name string

	// Services is a list of service names represented by the terminating gateway.
	Services []LinkedService `json:",omitempty"`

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
}

// LinkedService is a service that a terminating gateway represents.
type LinkedService struct {
	// A LinkedService cannot refer to other partitions.

	// Namespace is the namespace in which the service has its registration.
	Namespace string `json:",omitempty"`

	// Name is the name of the service, as defined in Consul's catalog.
	Name string `json:",omitempty"`

	// CAFile is the optional path to a CA certificate to use for TLS connections
	// from the gateway to the linked service.
	CAFile string `json:",omitempty" alias:"ca_file"`

	// CertFile is the optional path to a client certificate to use for TLS connections
	// from the gateway to the linked service.
	CertFile string `json:",omitempty" alias:"cert_file"`

	// KeyFile is the optional path to a private key to use for TLS connections
	// from the gateway to the linked service.
	KeyFile string `json:",omitempty" alias:"key_file"`

	// SNI is the optional name to specify during the TLS handshake with a linked service.
	SNI string `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetKind() string { return g.Kind }

// GetName implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetName() string { return g.Name }

// GetPartition implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetPartition() string { return g.Partition }

// GetNamespace implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetNamespace() string { return g.Namespace }

// GetMeta implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetMeta() map[string]string { return g.Meta }

// GetCreateIndex implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetCreateIndex() uint64 { return g.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (g *TerminatingGatewayConfigEntry) GetModifyIndex() uint64 { return g.ModifyIndex }

// APIGatewayConfigEntry manages the configuration of an API gateway with the
// given name.
type APIGatewayConfigEntry struct { //nolint:revive // exported: the public API keeps the Consul name (ADR-0023).
	// Kind is the kind of the config entry. Set it to api.APIGateway.
	Kind string

	// Name is the name of the API gateway service of this config entry. Use
	// the name of the service definition.
	Name string

	Meta map[string]string `json:",omitempty"`

	// Listeners is the set of listener configuration to which an API Gateway
	// might bind.
	Listeners []APIGatewayListener
	// Status is the asynchronous status that an APIGateway gives to the user.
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
func (g *APIGatewayConfigEntry) GetKind() string { return g.Kind }

// GetName implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetName() string { return g.Name }

// GetPartition implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetPartition() string { return g.Partition }

// GetNamespace implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetNamespace() string { return g.Namespace }

// GetMeta implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetMeta() map[string]string { return g.Meta }

// GetCreateIndex implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetCreateIndex() uint64 { return g.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (g *APIGatewayConfigEntry) GetModifyIndex() uint64 { return g.ModifyIndex }

// APIGatewayListener is one listener of an APIGateway.
type APIGatewayListener struct { //nolint:revive // exported: the public API keeps the Consul name (ADR-0023).
	// Name is the name of the listener in a given gateway. It must be unique
	// in the gateway.
	Name string
	// Hostname is the host name to which the listener binds. If it is empty,
	// the listener accepts requests for all hostnames.
	Hostname string
	// Port is the port to which this listener binds.
	Port int
	// Protocol is the protocol of the listener. It must be `http` or `tcp`.
	Protocol string
	// TLS is the TLS settings for the listener.
	TLS APIGatewayTLSConfiguration
}

// APIGatewayTLSConfiguration specifies the TLS settings of a listener.
type APIGatewayTLSConfiguration struct { //nolint:revive // exported: the public API keeps the Consul name (ADR-0023).
	// Certificates is a set of references to the certificates that a gateway
	// listener uses to end TLS.
	Certificates []ResourceReference
	// MaxVersion is the maximum TLS version that the listener supports.
	MaxVersion string `json:",omitempty" alias:"tls_max_version"`
	// MinVersion is the minimum TLS version that the listener supports.
	MinVersion string `json:",omitempty" alias:"tls_min_version"`
	// CipherSuites is the subset of cipher suites that the listener permits.
	// It applies only to connections that use TLS 1.2 or earlier.
	CipherSuites []string `json:",omitempty" alias:"cipher_suites"`
}
