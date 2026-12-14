// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"time"
)

// The ClusterDiscoveryType values are the service discovery types of the
// cluster of a remote JWKS.
const (
	// DiscoveryTypeStrictDNS is the STRICT_DNS discovery type.
	DiscoveryTypeStrictDNS ClusterDiscoveryType = "STRICT_DNS"
	// DiscoveryTypeStatic is the STATIC discovery type.
	DiscoveryTypeStatic ClusterDiscoveryType = "STATIC"
	// DiscoveryTypeLogicalDNS is the LOGICAL_DNS discovery type.
	DiscoveryTypeLogicalDNS ClusterDiscoveryType = "LOGICAL_DNS"
	// DiscoveryTypeEDS is the EDS discovery type.
	DiscoveryTypeEDS ClusterDiscoveryType = "EDS"
	// DiscoveryTypeOriginalDST is the ORIGINAL_DST discovery type.
	DiscoveryTypeOriginalDST ClusterDiscoveryType = "ORIGINAL_DST"
)

// JWTProviderConfigEntry is the config entry of a JWT provider.
type JWTProviderConfigEntry struct {
	// Kind is the kind of the config entry. It must be "jwt-provider".
	Kind string `json:",omitempty"`

	// Name is the name of the provider.
	Name string `json:",omitempty"`

	// JSONWebKeySet defines a JSON Web Key Set. It gives the location of the
	// key set on disk, or the method to get the key set from a remote server.
	JSONWebKeySet *JSONWebKeySet `json:",omitempty" alias:"json_web_key_set"`

	// Issuer is the entity that must issue the JWT.
	// This value must match the "iss" claim of the token.
	Issuer string `json:",omitempty"`

	// Audiences is the set of audiences that the JWT can access. If the set
	// is not empty, each JWT that this provider verifies must address at least
	// one of these audiences. Else the JWT is not valid.
	Audiences []string `json:",omitempty"`

	// Locations are the locations of the JWT in the requests.
	// Envoy examines all of these locations to get a JWT.
	// If there are no locations, Envoy uses these locations:
	// 1. The Authorization header with the Bearer schema:
	//    "Authorization: Bearer <token>"
	// 2. The access_token query parameter.
	Locations []*JWTLocation `json:",omitempty"`

	// `Forwarding` defines the rules that send the verified JWTs to the backend.
	Forwarding *JWTForwardingConfig `json:",omitempty"`

	// ClockSkewSeconds is the maximum permitted time difference from clock
	// skew for the validation of the "exp" (Expiration) and "nbf"
	// (Not Before) claims.
	//
	// The default value is 30 seconds.
	ClockSkewSeconds int `json:",omitempty" alias:"clock_skew_seconds"`

	// CacheConfig defines the cache of the validation results of the JWTs
	// that the proxy saw before. A cache makes the proxy verify a token more
	// quickly when the proxy gets the same token many times.
	CacheConfig *JWTCacheConfig `json:",omitempty" alias:"cache_config"`

	// Meta is the metadata of the config entry.
	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. Only
	// the server sets this field.
	CreateIndex uint64 `json:",omitempty"`

	// ModifyIndex is the index for the check-and-set operations. You can also
	// put it in the WaitIndex of the QueryOptions to make a query that waits
	// for a change.
	ModifyIndex uint64 `json:",omitempty"`

	// Partition is the partition of the JWTProviderConfigEntry. Only Consul
	// Enterprise has partitions.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the JWTProviderConfigEntry. Only Consul
	// Enterprise has namespaces.
	Namespace string `json:",omitempty"`
}

// JWTLocation is a location of the JWT in the requests.
//
// You can set only one of Header, QueryParam, or Cookie.
type JWTLocation struct {
	// Header defines how to get a JWT from an HTTP request header.
	Header *JWTLocationHeader `json:",omitempty"`

	// QueryParam defines how to get a JWT from an HTTP request
	// query parameter.
	QueryParam *JWTLocationQueryParam `json:",omitempty" alias:"query_param"`

	// Cookie defines how to get a JWT from an HTTP request cookie.
	Cookie *JWTLocationCookie `json:",omitempty"`
}

// JWTLocationHeader defines how to get a JWT from an HTTP
// request header.
type JWTLocationHeader struct {
	// Name is the name of the header that contains the token.
	Name string `json:",omitempty"`

	// ValuePrefix is an optional prefix in front of the token in the
	// header value.
	// For example, "Bearer " is a standard value prefix for the header
	// "Authorization", but the prefix is not part of the token:
	// "Authorization: Bearer <token>"
	ValuePrefix string `json:",omitempty" alias:"value_prefix"`

	// Forward tells the proxy to send the header with the JWT to the backend
	// after the proxy verifies the token. If false, the proxy does not send
	// the header to the backend.
	//
	// The default value is false.
	Forward bool `json:",omitempty"`
}

// JWTLocationQueryParam defines how to get a JWT from an HTTP request query parameter.
type JWTLocationQueryParam struct {
	// Name is the name of the query parameter that contains the token.
	Name string `json:",omitempty"`
}

// JWTLocationCookie defines how to get a JWT from an HTTP request cookie.
type JWTLocationCookie struct {
	// Name is the name of the cookie that contains the token.
	Name string `json:",omitempty"`
}

// JWTForwardingConfig defines how the proxy sends a verified JWT to the
// backend.
type JWTForwardingConfig struct {
	// HeaderName is the name of the header that the proxy uses to send a
	// verified JWT to the backend. The verified JWT can come from any location
	// (query parameter, header, or cookie).
	//
	// The header value has the base64-URL encoding. The value has no padding
	// unless PadForwardPayloadHeader is true.
	HeaderName string `json:",omitempty" alias:"header_name"`

	// PadForwardPayloadHeader tells the proxy to add padding to the base64
	// token that it sends with ForwardPayloadHeader.
	//
	// The default value is false.
	PadForwardPayloadHeader bool `json:",omitempty" alias:"pad_forward_payload_header"`
}

// JSONWebKeySet defines a key set. It gives the location of the key set on
// disk, or the method to get the key set from a remote server.
//
// You must set exactly one of Local or Remote.
type JSONWebKeySet struct {
	// Local gives a local source for the key set.
	Local *LocalJWKS `json:",omitempty"`

	// Remote tells how to get a key set from a remote server.
	Remote *RemoteJWKS `json:",omitempty"`
}

// LocalJWKS gives a location for a local JWKS.
//
// You can set only one of String and Filename.
type LocalJWKS struct {
	// JWKS contains a base64 JWKS.
	JWKS string `json:",omitempty"`

	// Filename is a location on disk that contains the JWKS. If you set it,
	// the file must be on the disk of ALL proxies that have intentions that
	// refer to this provider.
	Filename string `json:",omitempty"`
}

// RemoteJWKS tells how to get a JWKS from a remote server.
type RemoteJWKS struct {
	// URI is the URI of the server that the proxy queries for the JWKS.
	URI string `json:",omitempty"`

	// RequestTimeoutMs is the time limit in milliseconds of a request for
	// the JWKS.
	RequestTimeoutMs int `json:",omitempty" alias:"request_timeout_ms"`

	// CacheDuration is the duration after which the cached keys expire.
	//
	// The default value is 5 minutes.
	CacheDuration time.Duration `json:",omitempty" alias:"cache_duration"`

	// FetchAsynchronously tells the proxy to get the JWKS when a client
	// request arrives. The client requests wait until the proxy has the JWKS.
	// If false, the proxy listener waits for the JWKS before it starts.
	//
	// The default value is false.
	FetchAsynchronously bool `json:",omitempty" alias:"fetch_asynchronously"`

	// RetryPolicy defines a retry policy for the requests for the JWKS.
	//
	// The default is no retry.
	RetryPolicy *JWKSRetryPolicy `json:",omitempty" alias:"retry_policy"`

	// JWKSCluster defines how the proxy gets the JWKS from the Remote URI.
	JWKSCluster *JWKSCluster `json:",omitempty" alias:"jwks_cluster"`
}

// JWKSCluster defines the cluster that the proxy uses to get a remote JWKS.
type JWKSCluster struct {
	// DiscoveryType is the service discovery type that finds the cluster.
	//
	// The default is STRICT_DNS.
	// The other options are STATIC, LOGICAL_DNS, EDS or ORIGINAL_DST.
	DiscoveryType ClusterDiscoveryType `json:",omitempty" alias:"discovery_type"`

	// TLSCertificates refers to the certificate authority certificates that
	// the proxy uses to verify a peer certificate.
	// If you do not set it, the proxy does not verify a peer certificate.
	//
	// It must be either CaCertificateProviderInstance or TrustedCA.
	TLSCertificates *JWKSTLSCertificate `json:",omitempty" alias:"tls_certificates"`

	// ConnectTimeout is the time limit for new network connections to hosts
	// in the cluster. If you do not set it, the proxy uses 5s.
	ConnectTimeout time.Duration `json:",omitempty" alias:"connect_timeout"`
}

// ClusterDiscoveryType is the service discovery type of a JWKS cluster.
type ClusterDiscoveryType string

// JWKSTLSCertificate refers to the certificate authority certificates that the
// proxy uses to verify a peer certificate.
// If you do not set it, the proxy does not verify a peer certificate.
//
// It must be either CaCertificateProviderInstance or TrustedCA.
type JWKSTLSCertificate struct {
	// CaCertificateProviderInstance is the certificate provider instance that
	// gives the TLS certificates.
	CaCertificateProviderInstance *JWKSTLSCertProviderInstance `json:",omitempty" alias:"ca_certificate_provider_instance"`

	// TrustedCA defines the TLS certificate data that contains the certificate
	// authority certificates. The proxy uses them to verify a peer certificate.
	//
	// You must set exactly one of Filename, EnvironmentVariable, InlineString or InlineBytes.
	TrustedCA *JWKSTLSCertTrustedCA `json:",omitempty" alias:"trusted_ca"`
}

// JWKSTLSCertTrustedCA defines the TLS certificate data that contains the
// certificate authority certificates. The proxy uses them to verify a peer
// certificate.
//
// You must set exactly one of Filename, EnvironmentVariable, InlineString or InlineBytes.
type JWKSTLSCertTrustedCA struct {
	Filename            string `json:",omitempty" alias:"filename"`
	EnvironmentVariable string `json:",omitempty" alias:"environment_variable"`
	InlineString        string `json:",omitempty" alias:"inline_string"`
	InlineBytes         []byte `json:",omitempty" alias:"inline_bytes"`
}

// JWKSTLSCertProviderInstance is a certificate provider instance that gives
// the TLS certificates of a JWKS cluster.
type JWKSTLSCertProviderInstance struct {
	// InstanceName is the name of the certificate provider instance.
	//
	// The default value is "default".
	InstanceName string `json:",omitempty" alias:"instance_name"`

	// CertificateName identifies the certificate instances or types. For
	// example, "ROOTCA" identifies a root certificate (validation context), and
	// "example.com" identifies a certificate for that domain.
	//
	// The default value is the empty string.
	CertificateName string `json:",omitempty" alias:"certificate_name"`
}

// JWKSRetryPolicy is the retry policy for the requests for a remote JWKS.
type JWKSRetryPolicy struct {
	// NumRetries is the number of times that the proxy tries again to get the
	// JWKS. Each retry waits for an exponential backoff with jitter. The base
	// interval is 1s and the maximum is 10s.
	//
	// The default value is 0.
	NumRetries int `json:",omitempty" alias:"num_retries"`

	// RetryPolicyBackOff is the backoff policy.
	//
	// The default is the backoff policy of Envoy.
	RetryPolicyBackOff *RetryPolicyBackOff `json:",omitempty" alias:"retry_policy_back_off"`
}

// RetryPolicyBackOff is the backoff policy between the retries.
type RetryPolicyBackOff struct {
	// BaseInterval is the base interval from which Envoy calculates the next
	// backoff.
	//
	// The default value of Envoy is 1s.
	BaseInterval time.Duration `json:",omitempty" alias:"base_interval"`

	// MaxInterval is the maximum interval between the retries.
	// It is optional, but it must be equal to or more than BaseInterval.
	//
	// The default is 10 times BaseInterval.
	MaxInterval time.Duration `json:",omitempty" alias:"max_interval"`
}

// JWTCacheConfig defines the cache of the JWT validation results.
type JWTCacheConfig struct {
	// Size is the maximum number of JWT validation results in the cache.
	//
	// The default is 0. The value 0 stops the cache of the JWTs.
	Size int `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetKind() string {
	return JWTProvider
}

// GetName implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetName() string { return e.Name }

// GetMeta implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetCreateIndex implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetCreateIndex() uint64 { return e.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetModifyIndex() uint64 { return e.ModifyIndex }

// GetPartition implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetPartition() string { return e.Partition }

// GetNamespace implements ConfigEntry.
func (e *JWTProviderConfigEntry) GetNamespace() string { return e.Namespace }
