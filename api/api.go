// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-cleanhttp"
	"github.com/hashicorp/go-rootcerts"
)

const (
	// HTTPAddrEnvName is the name of the environment variable that sets the
	// HTTP address when the command has no -http-addr option.
	HTTPAddrEnvName = "MISO_HTTP_ADDR"

	// HTTPTokenEnvName is the name of the environment variable that sets the
	// HTTP token.
	HTTPTokenEnvName = "MISO_HTTP_TOKEN" //nolint:gosec // G101: this is the name of an environment variable, not a credential.

	// HTTPTokenFileEnvName is the name of the environment variable that sets
	// the HTTP token file.
	HTTPTokenFileEnvName = "MISO_HTTP_TOKEN_FILE" //nolint:gosec // G101: this is the name of an environment variable, not a credential.

	// HTTPAuthEnvName is the name of the environment variable that sets the
	// HTTP authentication header.
	HTTPAuthEnvName = "MISO_HTTP_AUTH"

	// HTTPSSLEnvName is the name of the environment variable that tells the
	// client to use HTTPS.
	HTTPSSLEnvName = "MISO_HTTP_SSL"

	// HTTPCAFile is the name of the environment variable that sets the CA
	// file for TLS connections to the agent.
	HTTPCAFile = "MISO_CACERT"

	// HTTPCAPath is the name of the environment variable that sets the
	// directory of CA certificates for TLS connections to the agent.
	HTTPCAPath = "MISO_CAPATH"

	// HTTPClientCert is the name of the environment variable that sets the
	// client certificate file for TLS connections to the agent.
	HTTPClientCert = "MISO_CLIENT_CERT"

	// HTTPClientKey is the name of the environment variable that sets the
	// client key file for TLS connections to the agent.
	HTTPClientKey = "MISO_CLIENT_KEY"

	// HTTPTLSServerName is the name of the environment variable that sets the
	// SNI server name of TLS connections.
	HTTPTLSServerName = "MISO_TLS_SERVER_NAME"

	// HTTPSSLVerifyEnvName is the name of the environment variable that can
	// turn off the check of the server certificate.
	HTTPSSLVerifyEnvName = "MISO_HTTP_SSL_VERIFY"

	// GRPCAddrEnvName is the name of the environment variable that sets the
	// gRPC address for the Envoy command. The client of this package does not
	// use it. It is here with the other names of environment variables.
	GRPCAddrEnvName = "MISO_GRPC_ADDR"

	// GRPCCAFileEnvName is the name of the environment variable that sets the
	// CA file for gRPC TLS connections.
	GRPCCAFileEnvName = "MISO_GRPC_CACERT"

	// GRPCCAPathEnvName is the name of the environment variable that sets the
	// directory of CA certificates for gRPC TLS connections.
	GRPCCAPathEnvName = "MISO_GRPC_CAPATH"

	// HTTPNamespaceEnvName is the name of the environment variable that sets
	// the default namespace. A request can set a different namespace.
	HTTPNamespaceEnvName = "MISO_NAMESPACE"

	// HTTPPartitionEnvName is the name of the environment variable that sets
	// the default partition. A request can set a different partition.
	HTTPPartitionEnvName = "MISO_PARTITION"

	// QueryBackendStreaming is the query backend that uses a stream of
	// events.
	QueryBackendStreaming = "streaming"

	// QueryBackendBlockingQuery is the query backend that waits for a change
	// of the index.
	QueryBackendBlockingQuery = "blocking-query"
)

const (
	// schemeHTTP and schemeHTTPS are the URI schemes of the agent address.
	schemeHTTP  = "http"
	schemeHTTPS = "https"

	// headerTrue is the value of a true response header.
	headerTrue = "true"

	// maxDurationMillis is the maximum number of milliseconds in a
	// time.Duration.
	maxDurationMillis = uint64(math.MaxInt64 / int64(time.Millisecond))
)

// StatusError is the error of a response with a status code that the client
// does not expect.
type StatusError struct {
	Code int
	Body string
}

func (e StatusError) Error() string {
	return fmt.Sprintf("Unexpected response code: %d (%s)", e.Code, e.Body)
}

// QueryOptions holds the options of a query.
type QueryOptions struct {
	// Namespace replaces the `default` namespace. Only Consul Enterprise has
	// namespaces.
	Namespace string

	// Partition replaces the `default` partition. Only Consul Enterprise has
	// partitions.
	Partition string

	// Datacenter replaces the datacenter of the Config.
	Datacenter string

	// Peer is the name of a peer for the query.
	Peer string

	// AllowStale lets any server, not only the leader, answer a read. This
	// gives a shorter latency and a higher throughput.
	AllowStale bool

	// RequireConsistent makes the read fully consistent. It costs more, but
	// the read is never stale.
	RequireConsistent bool

	// UseCache asks the agent to give the result from its local cache. See
	// https://www.consul.io/api/features/caching.html.
	UseCache bool

	// MaxAge is the maximum age of a cached result when UseCache is true. The
	// agent fetches a new result if the cached result is older. If the fetch
	// fails, the agent returns the error. To accept a stale result after an
	// error, set StaleIfError to a longer time. An endpoint that refreshes its
	// cache in the background does not use MaxAge. See
	// https://www.consul.io/api/features/caching.html.
	MaxAge time.Duration

	// StaleIfError is the maximum age of a cached result that the client
	// accepts when the servers cannot give a new result. Use it only when
	// UseCache is true and MaxAge is less than StaleIfError and not 0. An
	// endpoint that refreshes its cache in the background does not use it.
	// See https://www.consul.io/api/features/caching.html.
	StaleIfError time.Duration

	// WaitIndex makes the query wait until the index is more than WaitIndex
	// or until the wait time ends.
	WaitIndex uint64

	// WaitHash makes the query wait until the hash of the response changes.
	// Some endpoints use it in place of WaitIndex, because their data is not
	// in Raft. An example is the proxy configuration of the local agent.
	WaitHash string

	// WaitTime is the maximum time of a wait. The default is the wait time of
	// the Config.
	WaitTime time.Duration

	// Token is the ACL token of the request. It replaces the default token of
	// the agent.
	Token string

	// Near is a node name. The server sorts the results by the estimated
	// round trip time from that node, shortest first. "_agent" is the node of the agent.
	Near string

	// NodeMeta selects the nodes with these metadata keys and values. Use
	// only one key and value pair.
	NodeMeta map[string]string

	// RelayFactor is the number of other random nodes that relay the
	// responses of a keyring operation to the sender. The value must be from
	// 0 to 5.
	RelayFactor uint8

	// LocalOnly makes a keyring list query only go to local servers. It does
	// not send WAN traffic.
	LocalOnly bool

	// Connect makes a prepared query return only Connect services.
	Connect bool

	// ctx is an optional context for the HTTP request. Use Context and
	// WithContext to read and set it.
	ctx context.Context

	// Filter is a go-bexpr expression that selects the data to return.
	Filter string

	// MergeCentralConfig merges the proxy-defaults/global and
	// service-defaults/:service config entries into the service definition
	// of the response. The response then has the full service definition,
	// also if the catalog does not have it in that form.
	MergeCentralConfig bool

	// Global asks for data from all the datacenters. Only the operator usage
	// requests use it.
	Global bool
}

// Context returns the context of the query, or context.Background if it has
// none.
func (o *QueryOptions) Context() context.Context {
	if o != nil && o.ctx != nil {
		return o.ctx
	}
	return context.Background()
}

// WithContext returns a copy of the options with the context ctx.
func (o *QueryOptions) WithContext(ctx context.Context) *QueryOptions {
	o2 := new(QueryOptions)
	if o != nil {
		*o2 = *o
	}
	o2.ctx = ctx
	return o2
}

// WriteOptions holds the options of a write.
type WriteOptions struct {
	// Namespace replaces the `default` namespace. Only Consul Enterprise has
	// namespaces.
	Namespace string

	// Partition replaces the `default` partition. Only Consul Enterprise has
	// partitions.
	Partition string

	// Datacenter replaces the datacenter of the Config.
	Datacenter string

	// Token is the ACL token of the request. It replaces the default token of
	// the agent.
	Token string

	// RelayFactor is the number of other random nodes that relay the
	// responses of a keyring operation to the sender. The value must be from
	// 0 to 5.
	RelayFactor uint8

	// ctx is an optional context for the HTTP request. Use Context and
	// WithContext to read and set it.
	ctx context.Context
}

// Context returns the context of the write, or context.Background if it has
// none.
func (o *WriteOptions) Context() context.Context {
	if o != nil && o.ctx != nil {
		return o.ctx
	}
	return context.Background()
}

// WithContext returns a copy of the options with the context ctx.
func (o *WriteOptions) WithContext(ctx context.Context) *WriteOptions {
	o2 := new(WriteOptions)
	if o != nil {
		*o2 = *o
	}
	o2.ctx = ctx
	return o2
}

// QueryMeta holds the metadata of a query response.
type QueryMeta struct {
	// LastIndex is the index of the response. Use it as the WaitIndex of the
	// next query that waits for a change.
	LastIndex uint64

	// LastContentHash is the content hash of the response. Use it as the
	// WaitHash of the next query that waits for a change. An endpoint that
	// does not support hashes returns an empty hash.
	LastContentHash string

	// LastContact is the time since the server that answered had contact
	// with the leader.
	LastContact time.Duration

	// KnownLeader is true if the cluster has a known leader.
	KnownLeader bool

	// RequestTime is the duration of the request.
	RequestTime time.Duration

	// AddressTranslationEnabled is true if the agent translates the
	// addresses of the HTTP responses.
	AddressTranslationEnabled bool

	// CacheHit is true if the agent gave the result from its local cache.
	CacheHit bool

	// CacheAge is the age of the cached result. It has a value only for a
	// cached request.
	CacheAge time.Duration

	// QueryBackend is the backend that answered the request.
	QueryBackend string

	// DefaultACLPolicy is the ACL decision when no policy applies. "allow"
	// means that the ACLs are deny lists. "deny" means that the ACLs are
	// allow lists.
	DefaultACLPolicy string

	// ResultsFilteredByACLs is true when the ACLs removed some results of the
	// query. If it is false, the ACLs removed nothing, or the endpoint does
	// not support this flag.
	ResultsFilteredByACLs bool
}

// WriteMeta holds the metadata of a write response.
type WriteMeta struct {
	// RequestTime is the duration of the request.
	RequestTime time.Duration
}

// HttpBasicAuth holds the credentials of HTTP basic authentication.
type HttpBasicAuth struct { //nolint:revive // var-naming: the public API keeps the Consul name (ADR-0023).
	// Username is the user name of HTTP basic authentication.
	Username string

	// Password is the password of HTTP basic authentication.
	Password string
}

// Config holds the configuration of a new client.
type Config struct {
	// Address is the address of the agent.
	Address string

	// Scheme is the URI scheme of the agent address.
	Scheme string

	// PathPrefix is the prefix of the URIs when an API gateway (a reverse
	// proxy) is in front of the agent. The API gateway must remove the
	// prefix before it sends the request to the agent.
	PathPrefix string

	// Datacenter is the datacenter of the requests. The default is the
	// datacenter of the agent.
	Datacenter string

	// Transport is the transport of the HTTP client.
	Transport *http.Transport

	// HttpClient is the HTTP client. If it is nil, the client makes one.
	HttpClient *http.Client //nolint:revive // var-naming: the public API keeps the Consul name (ADR-0023).

	// HttpAuth holds the credentials of HTTP basic authentication.
	HttpAuth *HttpBasicAuth //nolint:revive // var-naming: the public API keeps the Consul name (ADR-0023).

	// WaitTime is the maximum time that a watch waits. If it is 0, the agent
	// uses its default.
	WaitTime time.Duration

	// Token is the ACL token of the requests. It replaces the default token
	// of the agent.
	Token string

	// TokenFile is a file that holds the token. NewClient reads it one time.
	TokenFile string

	// Namespace is the namespace of a request when the QueryOptions have no
	// namespace.
	Namespace string

	// Partition is the partition of a request when the QueryOptions have no
	// partition.
	Partition string

	TLSConfig TLSConfig

	// DisableEnvironment makes NewClient ignore the MISO_* environment
	// variables. Then an empty field keeps its built-in default value. A
	// program that has its own configuration uses it. NewConfig sets it.
	DisableEnvironment bool
}

// TLSConfig holds the TLS settings of the connections to the agent.
type TLSConfig struct {
	// Address is the optional address of the agent. The client removes the
	// port and uses the host as the ServerName of the TLS configuration.
	Address string

	// CAFile is the optional path of the CA certificate. The default is the
	// system bundle.
	CAFile string

	// CAPath is the optional path of a directory of CA certificates. The
	// default is the system bundle.
	CAPath string

	// CAPem is the optional PEM CA certificate. The default is the system
	// bundle.
	CAPem []byte

	// CertFile is the optional path of the client certificate. If you set it,
	// also set KeyFile.
	CertFile string

	// CertPEM is the optional PEM client certificate. If you set it, also set
	// KeyPEM.
	CertPEM []byte

	// KeyFile is the optional path of the private key. If you set it, also
	// set CertFile.
	KeyFile string

	// KeyPEM is the optional PEM private key. If you set it, also set CertPEM.
	KeyPEM []byte

	// InsecureSkipVerify turns off the check of the server certificate.
	InsecureSkipVerify bool
}

// NewConfig returns the built-in default configuration of the client. It does
// not read the environment, and it sets DisableEnvironment. So NewClient also
// does not read the environment. The client keeps idle connections in a pool.
func NewConfig() *Config {
	return &Config{
		Address:            "127.0.0.1:8500",
		Scheme:             schemeHTTP,
		Transport:          cleanhttp.DefaultPooledTransport(),
		DisableEnvironment: true,
	}
}

// DefaultConfig returns the default configuration of the client. The client
// keeps idle connections in a pool and uses them again. This is the correct
// configuration for a client that lives for a long time. If you make many
// clients, the idle connections can collect. Then use DefaultNonPooledConfig.
func DefaultConfig() *Config {
	return defaultConfig(nil, cleanhttp.DefaultPooledTransport())
}

// DefaultConfigWithLogger is the same as DefaultConfig, but it uses logger.
func DefaultConfigWithLogger(logger *slog.Logger) *Config {
	return defaultConfig(logger, cleanhttp.DefaultPooledTransport())
}

// DefaultNonPooledConfig returns a default configuration of the client that
// does not keep a pool of connections. The client connects to the agent for
// each request. Use it if you make many clients during the life of the
// application, so that idle connections do not collect.
func DefaultNonPooledConfig() *Config {
	return defaultConfig(nil, cleanhttp.DefaultTransport())
}

// defaultConfig returns the default configuration of the client with the
// transport transport. The environment variables change the defaults.
func defaultConfig(logger *slog.Logger, transport *http.Transport) *Config {
	if logger == nil {
		logger = slog.Default().With("@module", "miso-api")
	}

	config := NewConfig()
	config.DisableEnvironment = false
	config.Transport = transport

	if addr := os.Getenv(HTTPAddrEnvName); addr != "" {
		config.Address = addr
	}
	if tokenFile := os.Getenv(HTTPTokenFileEnvName); tokenFile != "" {
		config.TokenFile = tokenFile
	}
	if token := os.Getenv(HTTPTokenEnvName); token != "" {
		config.Token = token
	}
	if auth := os.Getenv(HTTPAuthEnvName); auth != "" {
		username, password, _ := strings.Cut(auth, ":") // semscope: allow(NASA-P10-07) a value with no colon is a user name with no password.
		config.HttpAuth = &HttpBasicAuth{
			Username: username,
			Password: password,
		}
	}
	if envBool(logger, HTTPSSLEnvName, false) {
		config.Scheme = schemeHTTPS
	}
	tlsConfigFromEnv(logger, &config.TLSConfig)
	if v := os.Getenv(HTTPNamespaceEnvName); v != "" {
		config.Namespace = v
	}
	if v := os.Getenv(HTTPPartitionEnvName); v != "" {
		config.Partition = v
	}
	return config
}

// tlsConfigFromEnv sets the fields of tlsConfig from the environment
// variables.
func tlsConfigFromEnv(logger *slog.Logger, tlsConfig *TLSConfig) {
	if v := os.Getenv(HTTPTLSServerName); v != "" {
		tlsConfig.Address = v
	}
	if v := os.Getenv(HTTPCAFile); v != "" {
		tlsConfig.CAFile = v
	}
	if v := os.Getenv(HTTPCAPath); v != "" {
		tlsConfig.CAPath = v
	}
	if v := os.Getenv(HTTPClientCert); v != "" {
		tlsConfig.CertFile = v
	}
	if v := os.Getenv(HTTPClientKey); v != "" {
		tlsConfig.KeyFile = v
	}
	// A value that does not parse keeps the check of the server certificate.
	if !envBool(logger, HTTPSSLVerifyEnvName, true) {
		tlsConfig.InsecureSkipVerify = true
	}
}

// envBool returns the bool value of the environment variable name. If the
// variable is empty or does not parse, it returns def. It logs a value that
// does not parse.
func envBool(logger *slog.Logger, name string, def bool) bool {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		logger.Warn(fmt.Sprintf("could not parse %s", name), "error", err)
		return def
	}
	return b
}

// SetupTLSConfig makes a tls.Config for the connections to the agent from
// tlsConfig.
func SetupTLSConfig(tlsConfig *TLSConfig) (*tls.Config, error) {
	tlsClientConfig := &tls.Config{
		InsecureSkipVerify: tlsConfig.InsecureSkipVerify, //nolint:gosec // G402: the caller turns off the check on purpose.
	}

	if tlsConfig.Address != "" {
		server, err := tlsServerName(tlsConfig.Address)
		if err != nil {
			return nil, err
		}
		tlsClientConfig.ServerName = server
	}

	certs, err := clientCertificates(tlsConfig)
	if err != nil {
		return nil, err
	}
	if certs != nil {
		tlsClientConfig.Certificates = certs
	}

	if tlsConfig.CAFile != "" || tlsConfig.CAPath != "" || len(tlsConfig.CAPem) != 0 {
		rootConfig := &rootcerts.Config{
			CAFile:        tlsConfig.CAFile,
			CAPath:        tlsConfig.CAPath,
			CACertificate: tlsConfig.CAPem,
		}
		if err := rootcerts.ConfigureTLS(tlsClientConfig, rootConfig); err != nil {
			return nil, err
		}
	}

	return tlsClientConfig, nil
}

// tlsServerName returns the host of address without the port.
func tlsServerName(address string) (string, error) {
	hasPort := strings.LastIndex(address, ":") > strings.LastIndex(address, "]")
	if !hasPort {
		return address, nil
	}
	server, _, err := net.SplitHostPort(address)
	return server, err
}

// clientCertificates loads the client certificate of tlsConfig. The files
// replace the PEM values. It returns nil if tlsConfig has no client
// certificate.
func clientCertificates(tlsConfig *TLSConfig) ([]tls.Certificate, error) {
	var certs []tls.Certificate

	switch {
	case len(tlsConfig.CertPEM) != 0 && len(tlsConfig.KeyPEM) != 0:
		tlsCert, err := tls.X509KeyPair(tlsConfig.CertPEM, tlsConfig.KeyPEM)
		if err != nil {
			return nil, err
		}
		certs = []tls.Certificate{tlsCert}
	case len(tlsConfig.CertPEM) != 0 || len(tlsConfig.KeyPEM) != 0:
		return nil, errors.New("both client cert and client key must be provided")
	}

	switch {
	case tlsConfig.CertFile != "" && tlsConfig.KeyFile != "":
		tlsCert, err := tls.LoadX509KeyPair(tlsConfig.CertFile, tlsConfig.KeyFile)
		if err != nil {
			return nil, err
		}
		certs = []tls.Certificate{tlsCert}
	case tlsConfig.CertFile != "" || tlsConfig.KeyFile != "":
		return nil, errors.New("both client cert and client key must be provided")
	}
	return certs, nil
}

// GenerateEnv returns the environment variables that give the same
// configuration as c.
func (c *Config) GenerateEnv() []string {
	env := make([]string, 0, 10)

	env = append(env,
		fmt.Sprintf("%s=%s", HTTPAddrEnvName, c.Address),
		fmt.Sprintf("%s=%s", HTTPTokenEnvName, c.Token),
		fmt.Sprintf("%s=%s", HTTPTokenFileEnvName, c.TokenFile),
		fmt.Sprintf("%s=%t", HTTPSSLEnvName, c.Scheme == schemeHTTPS),
		fmt.Sprintf("%s=%s", HTTPCAFile, c.TLSConfig.CAFile),
		fmt.Sprintf("%s=%s", HTTPCAPath, c.TLSConfig.CAPath),
		fmt.Sprintf("%s=%s", HTTPClientCert, c.TLSConfig.CertFile),
		fmt.Sprintf("%s=%s", HTTPClientKey, c.TLSConfig.KeyFile),
		fmt.Sprintf("%s=%s", HTTPTLSServerName, c.TLSConfig.Address),
		fmt.Sprintf("%s=%t", HTTPSSLVerifyEnvName, !c.TLSConfig.InsecureSkipVerify))

	if c.HttpAuth != nil {
		env = append(env, fmt.Sprintf("%s=%s:%s", HTTPAuthEnvName, c.HttpAuth.Username, c.HttpAuth.Password))
	} else {
		env = append(env, HTTPAuthEnvName+"=")
	}

	return env
}

// Client is a client of the HTTP API.
type Client struct {
	modifyLock sync.RWMutex
	headers    http.Header

	config Config
}

// Headers returns a copy of the headers of the requests. To change them, use
// AddHeader or SetHeaders.
func (c *Client) Headers() http.Header {
	c.modifyLock.RLock()
	defer c.modifyLock.RUnlock()
	return c.headers.Clone()
}

// AddHeader adds a header key and value. Concurrent calls are safe.
func (c *Client) AddHeader(key, value string) {
	c.modifyLock.Lock()
	defer c.modifyLock.Unlock()
	c.headers.Add(key, value)
}

// SetHeaders removes all the headers and uses headers from now on. If headers
// is nil, the requests have no added headers.
func (c *Client) SetHeaders(headers http.Header) {
	if headers == nil {
		headers = make(http.Header)
	}
	c.modifyLock.Lock()
	defer c.modifyLock.Unlock()
	c.headers = headers
}

// NewClient returns a new client. The default configuration fills the fields
// of config that have no value.
func NewClient(config *Config) (*Client, error) {
	defConfig := NewConfig()
	if !config.DisableEnvironment {
		defConfig = DefaultConfig()
	}
	applyConfigDefaults(config, defConfig)

	if config.HttpClient == nil {
		var err error
		config.HttpClient, err = NewHttpClient(config.Transport, config.TLSConfig)
		if err != nil {
			return nil, err
		}
	}

	if err := parseAddressScheme(config); err != nil {
		return nil, err
	}
	if err := loadToken(config, defConfig); err != nil {
		return nil, err
	}
	return &Client{config: *config, headers: make(http.Header)}, nil
}

// applyConfigDefaults copies the fields of defConfig to the fields of config
// that have no value. The HTTP client, the token and the token file are not
// in the copy.
func applyConfigDefaults(config, defConfig *Config) {
	if config.Address == "" {
		config.Address = defConfig.Address
	}
	if config.Scheme == "" {
		config.Scheme = defConfig.Scheme
	}
	if config.Transport == nil {
		config.Transport = defConfig.Transport
	}
	if config.TLSConfig.Address == "" {
		config.TLSConfig.Address = defConfig.TLSConfig.Address
	}
	if config.TLSConfig.CAFile == "" {
		config.TLSConfig.CAFile = defConfig.TLSConfig.CAFile
	}
	if config.TLSConfig.CAPath == "" {
		config.TLSConfig.CAPath = defConfig.TLSConfig.CAPath
	}
	if config.TLSConfig.CertFile == "" {
		config.TLSConfig.CertFile = defConfig.TLSConfig.CertFile
	}
	if config.TLSConfig.KeyFile == "" {
		config.TLSConfig.KeyFile = defConfig.TLSConfig.KeyFile
	}
	if !config.TLSConfig.InsecureSkipVerify {
		config.TLSConfig.InsecureSkipVerify = defConfig.TLSConfig.InsecureSkipVerify
	}
	if config.Namespace == "" {
		config.Namespace = defConfig.Namespace
	}
	if config.Partition == "" {
		config.Partition = defConfig.Partition
	}
}

// parseAddressScheme removes a scheme ("http://", "https://" or "unix://")
// from the address of config and applies it. For HTTP, it also moves a path
// of the address to the PathPrefix of a reverse proxy.
func parseAddressScheme(config *Config) error {
	scheme, rest, found := strings.Cut(config.Address, "://")
	if !found {
		return nil
	}

	switch scheme {
	case schemeHTTP:
		// Do not go back to HTTP if the caller asked for TLS.
	case schemeHTTPS:
		config.Scheme = schemeHTTPS
	case "unix":
		trans := cleanhttp.DefaultTransport()
		trans.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", rest)
		}
		httpClient, err := NewHttpClient(trans, config.TLSConfig)
		if err != nil {
			return err
		}
		config.HttpClient = httpClient
	default:
		return fmt.Errorf("Unknown protocol scheme: %s", scheme) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}
	config.Address = rest

	// A path after the host is the prefix of a reverse proxy. A change to
	// url.Parse breaks the old test cases.
	if scheme == schemeHTTP || scheme == schemeHTTPS {
		if host, prefix, ok := strings.Cut(rest, "/"); ok {
			config.Address = host
			config.PathPrefix = "/" + prefix
		}
	}
	return nil
}

// loadToken sets the token of config. A token file always replaces a token,
// because the client reads the file into the Token field. A client that
// comes from this configuration must read the file again. The order of
// precedence of the ACL token is:
//
//  1. The -token-file option.
//  2. The -token option.
//  3. The MISO_HTTP_TOKEN_FILE environment variable.
//  4. The MISO_HTTP_TOKEN environment variable.
func loadToken(config, defConfig *Config) error {
	switch {
	case config.TokenFile != "" && config.TokenFile != defConfig.TokenFile:
		token, err := readTokenFile(config.TokenFile)
		if err != nil {
			return err
		}
		if token != "" {
			config.Token = token
		}
	case config.Token != "" && defConfig.Token != config.Token:
		// The caller gave a token. Keep it.
	case defConfig.TokenFile != "":
		token, err := readTokenFile(defConfig.TokenFile)
		if err != nil {
			return err
		}
		if token != "" {
			config.Token = token
			config.TokenFile = defConfig.TokenFile
		}
	default:
		config.Token = defConfig.Token
	}
	return nil
}

// readTokenFile returns the token in the file path, without the spaces at
// the start and the end.
func readTokenFile(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is the token file of the configuration.
	if err != nil {
		return "", fmt.Errorf("Error loading token file %s : %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

// NewHttpClient returns an HTTP client with the transport transport and the
// TLS configuration tlsConf. If the transport has a TLS configuration, the
// client keeps it.
//
// HTTP/2 is not on. To turn it on for TLS, call http2.ConfigureTransport on
// the transport. agent/http_test.go:TestHTTPServer_H2 shows the full steps.
func NewHttpClient(transport *http.Transport, tlsConf TLSConfig) (*http.Client, error) { //nolint:revive,gocritic // var-naming and hugeParam: the public API keeps the Consul name and signature (ADR-0023).
	client := &http.Client{
		Transport: transport,
	}

	if transport.TLSClientConfig == nil {
		tlsClientConfig, err := SetupTLSConfig(&tlsConf)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = tlsClientConfig
	}

	return client, nil
}

// request holds the parts of a request before the client makes the HTTP
// request.
type request struct {
	config *Config
	method string
	url    *url.URL
	params url.Values
	body   io.Reader
	header http.Header
	obj    interface{}
	ctx    context.Context
}

// setQueryOptions adds the query options q to the request.
func (r *request) setQueryOptions(q *QueryOptions) {
	if q == nil {
		return
	}
	r.setQueryScope(q)
	r.setQueryWait(q)
	r.setQuerySelection(q)
	r.setQueryCache(q)
	if q.Token != "" {
		r.header.Set("X-Miso-Token", q.Token)
	}
	if q.RelayFactor != 0 {
		r.params.Set("relay-factor", strconv.Itoa(int(q.RelayFactor)))
	}
	if q.LocalOnly {
		r.params.Set("local-only", strconv.FormatBool(q.LocalOnly))
	}
	if q.MergeCentralConfig {
		r.params.Set("merge-central-config", "")
	}
	if q.Global {
		r.params.Set("global", "")
	}
	r.ctx = q.ctx
}

// setQueryScope adds the namespace, the partition, the datacenter and the
// peer of q to the request. The short names "ns" and "dc", and the long name
// "partition", stay for compatibility with the old tests.
func (r *request) setQueryScope(q *QueryOptions) {
	if q.Namespace != "" {
		r.params.Set("ns", q.Namespace)
	}
	if q.Partition != "" {
		r.params.Set("partition", q.Partition)
	}
	if q.Datacenter != "" {
		r.params.Set("dc", q.Datacenter)
	}
	if q.Peer != "" {
		r.params.Set("peer", q.Peer)
	}
}

// setQueryWait adds the consistency mode and the wait parameters of q to the
// request.
func (r *request) setQueryWait(q *QueryOptions) {
	if q.AllowStale {
		r.params.Set("stale", "")
	}
	if q.RequireConsistent {
		r.params.Set("consistent", "")
	}
	if q.WaitIndex != 0 {
		r.params.Set("index", strconv.FormatUint(q.WaitIndex, 10))
	}
	if q.WaitTime != 0 {
		r.params.Set("wait", durToMsec(q.WaitTime))
	}
	if q.WaitHash != "" {
		r.params.Set("hash", q.WaitHash)
	}
}

// setQuerySelection adds the parameters of q that select and sort the
// results to the request.
func (r *request) setQuerySelection(q *QueryOptions) {
	if q.Near != "" {
		r.params.Set("near", q.Near)
	}
	if q.Filter != "" {
		r.params.Set("filter", q.Filter)
	}
	for key, value := range q.NodeMeta {
		r.params.Add("node-meta", key+":"+value)
	}
	if q.Connect {
		r.params.Set("connect", headerTrue)
	}
}

// setQueryCache adds the cache parameters of q to the request. A consistent
// read does not use the cache.
func (r *request) setQueryCache(q *QueryOptions) {
	if !q.UseCache || q.RequireConsistent {
		return
	}
	r.params.Set("cached", "")

	cc := []string{}
	if q.MaxAge > 0 {
		cc = append(cc, fmt.Sprintf("max-age=%.0f", q.MaxAge.Seconds()))
	}
	if q.StaleIfError > 0 {
		cc = append(cc, fmt.Sprintf("stale-if-error=%.0f", q.StaleIfError.Seconds()))
	}
	if len(cc) > 0 {
		r.header.Set("Cache-Control", strings.Join(cc, ", "))
	}
}

// durToMsec converts a duration to a string in milliseconds. A positive
// duration that rounds to 0 ms becomes 1 ms, so that the wait is short. The
// server reads 0 ms as its long default wait.
func durToMsec(dur time.Duration) string {
	ms := dur / time.Millisecond
	if dur > 0 && ms == 0 {
		ms = 1
	}
	return fmt.Sprintf("%dms", ms)
}

// serverError is the text of a 500 error.
const serverError = "Unexpected response code: 500"

// IsRetryableError returns true for a 500 error of a server and for a network
// error. A later try of a read can succeed. Do not use it for writes: a write
// with such an error can have succeeded.
func IsRetryableError(err error) bool {
	if err == nil {
		return false
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}

	// StatusError keeps the text of serverError, so the text check finds it.
	return strings.Contains(err.Error(), serverError)
}

// setWriteOptions adds the write options q to the request. The short names
// "ns" and "dc" stay for compatibility.
func (r *request) setWriteOptions(q *WriteOptions) {
	if q == nil {
		return
	}
	if q.Namespace != "" {
		r.params.Set("ns", q.Namespace)
	}
	if q.Partition != "" {
		r.params.Set("partition", q.Partition)
	}
	if q.Datacenter != "" {
		r.params.Set("dc", q.Datacenter)
	}
	if q.Token != "" {
		r.header.Set("X-Miso-Token", q.Token)
	}
	if q.RelayFactor != 0 {
		r.params.Set("relay-factor", strconv.Itoa(int(q.RelayFactor)))
	}
	r.ctx = q.ctx
}

// toHTTP makes the HTTP request.
func (r *request) toHTTP() (*http.Request, error) {
	r.url.RawQuery = r.params.Encode()

	// Encode the object as the body if the request has no body.
	if r.body == nil && r.obj != nil {
		b, err := encodeBody(r.obj)
		if err != nil {
			return nil, err
		}
		r.body = b
	}

	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url.RequestURI(), r.body)
	if err != nil {
		return nil, err
	}

	// A host that starts with a slash is the path of a socket. Go 1.20.6 and
	// 1.19.11 check req.Host and refuse slashes, as a part of a CVE fix, so
	// use "localhost" as the host. See https://github.com/golang/go/issues/61431.
	if strings.HasPrefix(r.url.Host, "/") {
		r.url.Host = "localhost"
	}

	req.URL.Host = r.url.Host
	req.URL.Scheme = r.url.Scheme
	req.Host = r.url.Host
	req.Header = r.header

	// A request with a body must have a Content-Type. See
	// https://github.com/hashicorp/consul/issues/10011.
	if req.Body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	if r.config.HttpAuth != nil {
		req.SetBasicAuth(r.config.HttpAuth.Username, r.config.HttpAuth.Password)
	}
	return req, nil
}

// newRequest returns a new request with the defaults of the client.
// hasEscapedPath tells if the callers of the endpoint escape the name or the
// ID in the path with url.PathEscape. For these endpoints the request sends
// the escaped path, so a "/" in a name does not change the endpoint.
func hasEscapedPath(path string) bool {
	return strings.HasPrefix(path, "/v1/connect/intentions/") ||
		strings.HasPrefix(path, "/v1/query/") ||
		strings.HasPrefix(path, "/v1/discovery-chain/")
}

// requestURL makes the URL of a request. For the endpoints of
// hasEscapedPath, the caller escapes path, and the URL keeps it as RawPath.
// For the other endpoints, path has no escapes.
func requestURL(scheme, host, prefix, path string) *url.URL {
	u := &url.URL{Scheme: scheme, Host: host, Path: prefix + path}
	if !hasEscapedPath(path) {
		return u
	}
	if plain, err := url.PathUnescape(path); err == nil {
		u.Path = prefix + plain
		u.RawPath = prefix + path
	}
	return u
}

func (c *Client) newRequest(method, path string) *request {
	header := c.Headers()
	if header == nil {
		header = make(http.Header)
	}
	r := &request{
		config: &c.config,
		method: method,
		url:    requestURL(c.config.Scheme, c.config.Address, c.config.PathPrefix, path),
		params: make(map[string][]string),
		header: header,
	}

	if c.config.Datacenter != "" {
		r.params.Set("dc", c.config.Datacenter)
	}
	if c.config.Namespace != "" {
		r.params.Set("ns", c.config.Namespace)
	}
	if c.config.Partition != "" {
		r.params.Set("partition", c.config.Partition)
	}
	if c.config.WaitTime != 0 {
		r.params.Set("wait", durToMsec(r.config.WaitTime))
	}
	if c.config.Token != "" {
		r.header.Set("X-Miso-Token", r.config.Token)
	}
	return r
}

// doRequest sends the request and returns its duration and the response.
func (c *Client) doRequest(r *request) (time.Duration, *http.Response, error) {
	req, err := r.toHTTP()
	if err != nil {
		return 0, nil, err
	}
	start := time.Now()
	resp, err := c.config.HttpClient.Do(req)
	diff := time.Since(start)
	return diff, resp, err
}

// query sends a GET request to endpoint and decodes the response into out.
func (c *Client) query(endpoint string, out interface{}, q *QueryOptions) (*QueryMeta, error) {
	return c.queryWithParams(q.Context(), endpoint, nil, out, q)
}

// doRequestContext sends r with the context ctx.
func (c *Client) doRequestContext(ctx context.Context, r *request) (time.Duration, *http.Response, error) {
	r.ctx = ctx
	return c.doRequest(r) //nolint:contextcheck // r.ctx gives ctx to the request.
}

// queryWithParams sends a GET request to endpoint with the query parameters
// params and the context ctx, and decodes the response into out.
func (c *Client) queryWithParams(ctx context.Context, endpoint string, params map[string]string, out interface{}, q *QueryOptions) (*QueryMeta, error) {
	r := c.newRequest(http.MethodGet, endpoint)
	for name, value := range params {
		r.params.Set(name, value)
	}
	r.setQueryOptions(q)
	rtt, resp, err := c.doRequestContext(ctx, r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}
	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	if err := decodeBody(resp, out); err != nil {
		return nil, err
	}
	return qm, nil
}

// queryOptional sends a GET request to endpoint with the context ctx. For a
// 200 response, it decodes the response into out and returns true. For a 404
// response, it returns false and no error.
func (c *Client) queryOptional(ctx context.Context, endpoint string, out interface{}, q *QueryOptions) (bool, *QueryMeta, error) {
	r := c.newRequest(http.MethodGet, endpoint)
	r.setQueryOptions(q)
	rtt, resp, err := c.doRequestContext(ctx, r)
	if err != nil {
		return false, nil, err
	}
	defer closeResponseBody(resp)
	found, err := requireNotFoundOrOK(resp)
	if err != nil {
		return false, nil, err
	}
	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt
	if !found {
		return false, qm, nil
	}

	if err := decodeBody(resp, out); err != nil {
		return false, nil, err
	}
	return true, qm, nil
}

// queryValue sends a GET request to endpoint with the query parameters
// params and returns the decoded response.
func queryValue[T any](ctx context.Context, c *Client, endpoint string, params map[string]string, q *QueryOptions) (T, *QueryMeta, error) {
	var out T
	qm, err := c.queryWithParams(ctx, endpoint, params, &out, q)
	if err != nil {
		var zero T
		return zero, nil, err
	}
	return out, qm, nil
}

// queryPointer is queryValue, but it returns a pointer to the decoded
// response.
func queryPointer[T any](ctx context.Context, c *Client, endpoint string, params map[string]string, q *QueryOptions) (*T, *QueryMeta, error) {
	out, qm, err := queryValue[T](ctx, c, endpoint, params, q)
	if err != nil {
		return nil, nil, err
	}
	return &out, qm, nil
}

// queryOptionalPointer sends a GET request to endpoint and returns a pointer
// to the decoded response. For a 404 response, it returns nil and no error.
func queryOptionalPointer[T any](ctx context.Context, c *Client, endpoint string, q *QueryOptions) (*T, *QueryMeta, error) {
	var out T
	found, qm, err := c.queryOptional(ctx, endpoint, &out, q)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, qm, nil
	}
	return &out, qm, nil
}

// write sends a PUT request with the body in to endpoint. If out is not nil,
// it decodes the response into out.
func (c *Client) write(endpoint string, in, out interface{}, q *WriteOptions) (*WriteMeta, error) {
	return c.send(q.Context(), http.MethodPut, endpoint, in, out, q)
}

// send sends a request with the method method, the body in and the context
// ctx to endpoint. If in is nil, the request has no body. If out is not nil,
// it decodes the response into out.
func (c *Client) send(ctx context.Context, method, endpoint string, in, out interface{}, q *WriteOptions) (*WriteMeta, error) {
	r := c.newRequest(method, endpoint)
	r.setWriteOptions(q)
	r.obj = in
	rtt, resp, err := c.doRequestContext(ctx, r)
	if err != nil {
		return nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return nil, err
	}

	wm := &WriteMeta{RequestTime: rtt}
	if out != nil {
		if err := decodeBody(resp, &out); err != nil {
			return nil, err
		}
	} else if _, err := io.ReadAll(resp.Body); err != nil {
		return nil, err
	}
	return wm, nil
}

// doBoolRequest sends r and returns true if the response body has "true".
// The endpoints of the CAS writes and the deletes return "true" or "false".
func (c *Client) doBoolRequest(r *request) (bool, *WriteMeta, error) {
	rtt, resp, err := c.doRequest(r)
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

// sendPointer sends a request with the method method and the body in to
// endpoint, and returns a pointer to the decoded response.
func sendPointer[T any](ctx context.Context, c *Client, method, endpoint string, in interface{}, q *WriteOptions) (*T, *WriteMeta, error) {
	var out T
	wm, err := c.send(ctx, method, endpoint, in, &out, q)
	if err != nil {
		return nil, nil, err
	}
	return &out, wm, nil
}

// parseQueryMeta reads the query metadata from the headers of resp into q.
// It reads each header independently. A header that is not there, or that
// does not parse, leaves its field at the zero value. Some agent endpoints
// do not send all the headers.
func parseQueryMeta(resp *http.Response, q *QueryMeta) {
	header := resp.Header

	// A query with a content hash does not get an index.
	if index, ok := headerUint(header, "X-Miso-Index"); ok {
		q.LastIndex = index
	}
	q.LastContentHash = header.Get("X-Miso-ContentHash")
	if last, ok := headerUint(header, "X-Miso-LastContact"); ok {
		q.LastContact = clampDuration(last, time.Millisecond)
	}
	q.KnownLeader = header.Get("X-Miso-KnownLeader") == headerTrue
	q.AddressTranslationEnabled = header.Get("X-Miso-Translate-Addresses") == headerTrue
	q.ResultsFilteredByACLs = header.Get("X-Miso-Results-Filtered-By-ACLs") == headerTrue

	switch v := header.Get("X-Miso-Default-ACL-Policy"); v {
	case "allow", "deny":
		q.DefaultACLPolicy = v
	}

	if cacheStr := header.Get("X-Cache"); cacheStr != "" {
		q.CacheHit = strings.EqualFold(cacheStr, "HIT")
	}
	if age, ok := headerUint(header, "Age"); ok {
		q.CacheAge = clampDuration(age, time.Second)
	}

	switch v := header.Get("X-Miso-Query-Backend"); v {
	case QueryBackendStreaming, QueryBackendBlockingQuery:
		q.QueryBackend = v
	}
}

// headerUint returns the unsigned integer value of the header name. It
// returns false if the header is not there or does not parse.
func headerUint(header http.Header, name string) (uint64, bool) {
	v := header.Get(name)
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// clampDuration returns n times unit. The result stops at the maximum
// duration, so that a large header value cannot overflow. unit must be
// time.Millisecond or time.Second.
func clampDuration(n uint64, unit time.Duration) time.Duration {
	limit := maxDurationMillis
	if unit == time.Second {
		limit = maxDurationMillis / 1000
	}
	if n > limit {
		n = limit
	}
	return time.Duration(n) * unit
}

// decodeBody decodes the JSON body of resp into out.
func decodeBody(resp *http.Response, out interface{}) error {
	dec := json.NewDecoder(resp.Body)
	return dec.Decode(out)
}

// encodeBody encodes obj as a JSON request body.
func encodeBody(obj interface{}) (io.Reader, error) {
	buf := bytes.NewBuffer(nil)
	enc := json.NewEncoder(buf)
	if err := enc.Encode(obj); err != nil {
		return nil, err
	}
	return buf, nil
}

// requireOK returns an error if the status of resp is not 200.
func requireOK(resp *http.Response) error {
	return requireHTTPCodes(resp, http.StatusOK)
}

// requireHTTPCodes returns an error if the status of resp is not one of
// httpCodes.
func requireHTTPCodes(resp *http.Response, httpCodes ...int) error {
	for _, httpCode := range httpCodes {
		if resp.StatusCode == httpCode {
			return nil
		}
	}
	return generateUnexpectedResponseCodeError(resp)
}

// closeResponseBody reads resp.Body until EOF, and then closes it. The read
// lets the RoundTripper of the http.Client use the TCP connection again. See
// the documentation of net/http.Client.Do. The response is already read, so
// an error of the read or the close does not change the result.
func closeResponseBody(resp *http.Response) {
	_, _ = io.Copy(io.Discard, resp.Body) //nolint:errcheck // the caller has the response; this read only frees the connection. semscope: allow(NASA-P10-07) the same reason.
	_ = resp.Body.Close()                 //nolint:errcheck // the caller has the response; this close only frees the connection. semscope: allow(NASA-P10-07) the same reason.
}

// filterQuery adds the filter expression to the request if it is not empty.
func (r *request) filterQuery(filter string) {
	if filter == "" {
		return
	}
	r.params.Set("filter", filter)
}

// generateUnexpectedResponseCodeError reads the rest of the body, closes it
// and returns a StatusError with the status code and the body.
func generateUnexpectedResponseCodeError(resp *http.Response) error {
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, resp.Body) //nolint:errcheck // the error shows the part of the body that the read got. semscope: allow(NASA-P10-07) the same reason.
	closeResponseBody(resp)

	trimmed := strings.TrimSpace(buf.String())
	return StatusError{Code: resp.StatusCode, Body: trimmed}
}

// requireNotFoundOrOK returns true for a 200 response and false for a 404
// response. For another status, it returns an error.
func requireNotFoundOrOK(resp *http.Response) (bool, error) {
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, generateUnexpectedResponseCodeError(resp)
	}
}
