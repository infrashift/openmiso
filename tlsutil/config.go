// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package tlsutil makes the TLS configurations of the agent and wraps the
// connections in TLS.
package tlsutil

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/go-multierror"

	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbconfig"
	"github.com/infrashift/openmiso/types"
)

// ALPNWrapper puts a non-TLS connection in a TLS connection, or returns an
// error. It takes a datacenter and a node name. It uses them to set the SNI
// value and the next proto for ALPN.
//
// semscope: allow(NASA-P10-09) the RPC pool gets the wrapper of the configurator.
type ALPNWrapper func(dc, nodeName, alpnProto string, conn net.Conn) (net.Conn, error)

// DCWrapper puts a non-TLS connection in a TLS connection, or returns
// an error. It takes a datacenter as an argument.
//
// semscope: allow(NASA-P10-09) the RPC pool gets the wrapper of the configurator.
type DCWrapper func(dc string, conn net.Conn) (net.Conn, error)

// Wrapper is a variant of DCWrapper with a constant DC. Usually
// SpecificDC makes it from a DCWrapper.
//
// semscope: allow(NASA-P10-09) the RPC pool gets the wrapper of the configurator.
type Wrapper func(conn net.Conn) (net.Conn, error)

// goTLSVersion returns the Go internal value of a types.TLSVersion. It
// returns 0 for a version that it does not know.
func goTLSVersion(v types.TLSVersion) uint16 {
	switch v {
	case types.TLSVersionAuto, types.TLSv1_2:
		return tls.VersionTLS12
	case types.TLSv1_0:
		return tls.VersionTLS10
	case types.TLSv1_1:
		return tls.VersionTLS11
	case types.TLSv1_3:
		return tls.VersionTLS13
	default:
		return 0
	}
}

// ProtocolConfig contains configuration for a given protocol.
type ProtocolConfig struct {
	// VerifyIncoming verifies the authenticity of each connection that
	// comes in. The agent then accepts only TLS, not plain TCP. A TLS
	// connection must match a given certificate authority. Set it to make
	// the clients authenticate.
	VerifyIncoming bool

	// CAFile is a path to a certificate authority file. VerifyIncoming and
	// VerifyOutgoing use it to verify the TLS connection.
	CAFile string

	// CAPath is a path to a directory of certificate authority files.
	// VerifyIncoming and VerifyOutgoing use it to verify the TLS
	// connection.
	CAPath string

	// CertFile gives the TLS certificate of the TLS connections that the
	// agent serves. The agent needs it to serve TLS connections.
	CertFile string

	// KeyFile gives the TLS key of the TLS connections that the agent
	// serves. The agent needs it to serve TLS connections.
	KeyFile string

	// TLSMinVersion is the minimum TLS version that the agent accepts.

	TLSMinVersion types.TLSVersion

	// CipherSuites is the list of TLS cipher suites to use.
	//
	// We do not accept the raw 0xNNNN values from
	// https://golang.org/pkg/crypto/tls/#pkg-constants,
	// although IANA standardizes them. With them, the risk is higher that
	// an operator sets an insecure configuration by mistake.
	CipherSuites []types.TLSCipherSuite

	// VerifyOutgoing verifies the authenticity of each connection that
	// goes out. The agent then sends only TLS requests, not plain TCP
	// requests. A TLS connection must match a given certificate
	// authority. With it, the agent verifies the authenticity of the
	// server nodes.
	//
	// Note: this setting does not apply to the external gRPC configuration,
	// because the agent makes no connections out with that protocol.
	VerifyOutgoing bool

	// VerifyServerHostname makes the agent verify the hostname of the
	// servers. The certificate of the server must be valid for
	// server.<datacenter>.<domain>. So an attacker cannot restart a
	// client that it controls as a server, and then read the request
	// traffic or join the raft peers. The ideal default is on with
	// VerifyOutgoing, but the old clients must continue to operate.
	//
	// Note: this setting applies only to the Internal RPC configuration.
	VerifyServerHostname bool

	// UseAutoCert lets the external gRPC listener use the certificate and the
	// key from auto_encrypt or auto_config.
	UseAutoCert bool
}

// Config configures the Configurator.
type Config struct {
	// ServerMode tells if the configurator is part of a server agent or of a
	// client agent.
	ServerMode bool

	// InternalRPC configures the internal multiplexed RPC protocol.
	InternalRPC ProtocolConfig

	// GRPC configures the external (e.g. xDS) gRPC protocol.
	GRPC ProtocolConfig

	// HTTPS configures the external HTTPS protocol.
	HTTPS ProtocolConfig

	// Node name is the name we use to advertise. Defaults to hostname.
	NodeName string

	// ServerName is the name that the TLS certificate must match.
	ServerName string

	// Domain is the DNS domain of the cluster. The default is "miso."
	Domain string

	// EnableAgentTLSForChecks applies the TLS settings of the agent to the
	// HTTP client of the health checks. Then an HTTP check can show a client
	// certificate. It also verifies the server with the TLS configuration of
	// the agent (CA, cert, and key).
	EnableAgentTLSForChecks bool

	// AutoTLS makes the agent get its TLS certificates
	// automatically.
	AutoTLS bool
}

// SpecificDC sets a static datacenter and turns a
// DCWrapper into a Wrapper type.
func SpecificDC(dc string, tlsWrap DCWrapper) Wrapper {
	if tlsWrap == nil {
		return nil
	}
	return func(conn net.Conn) (net.Conn, error) {
		return tlsWrap(dc, conn)
	}
}

// protocolConfig contains the loaded state (e.g. x509 certificates) for a given
// ProtocolConfig.
type protocolConfig struct {
	// cert is the TLS certificate configured manually by the cert_file/key_file
	// options in the configuration file.
	cert *tls.Certificate

	// manualCAPEMs contains the PEM-encoded CA certificates provided manually by
	// the ca_file/ca_path options in the configuration file.
	manualCAPEMs []string

	// manualCAPool is a pool that has only manualCAPEM. Use it when the agent
	// must not trust the Connect CA (e.g. when AuthorizeServerConn verifies the
	// identity of a server).
	manualCAPool *x509.CertPool

	// combinedCAPool is a pool that has the manualCAPEMs and the certificates
	// from auto-config/auto-encrypt.
	combinedCAPool *x509.CertPool

	// useAutoCert tells if the TLS server or listener uses the auto-encrypt or
	// auto-config data. NOTE: It applies only to the external GRPC Server.
	useAutoCert bool

	// cipherSuites are the Go internal values of the cipher suites of the
	// configuration.
	cipherSuites []uint16
}

// Configurator provides tls.Config and net.Dial wrappers to enable TLS for
// clients and servers, for internal RPC, and external gRPC and HTTPS connections.
//
// Configurator receives an initial TLS configuration from agent configuration,
// and receives updates from config reloads, auto-encrypt, and auto-config.
type Configurator struct {
	// version increases each time the Configurator changes. Use only sync/atomic
	// to read or write it. It MUST be the first field in this struct, so that it
	// has 64-bit align. See https://golang.org/pkg/sync/atomic/#pkg-note-BUG.
	version uint64

	// lock synchronizes access to all fields on this struct except for logger and version.
	lock sync.RWMutex
	base *Config
	// peerDatacenterUseTLS is a map of DC name to a bool. The bool tells if the
	// DC uses TLS for RPC requests.
	peerDatacenterUseTLS map[string]bool

	grpc        protocolConfig
	https       protocolConfig
	internalRPC protocolConfig

	// autoTLS stores the configuration that comes from:
	// - The auto-encrypt or auto-config features for client agents
	// - The servercert.CertManager for server agents.
	autoTLS struct {
		extraCAPems          []string
		connectCAPems        []string
		cert                 *tls.Certificate
		verifyServerHostname bool
		peeringServerName    string
	}

	// No lock protects logger. Do not change it after the Configurator
	// starts.
	logger *slog.Logger

	// logCtx is the context of the trace lines. A trace line needs no
	// request context, so the Configurator keeps one background context.
	logCtx context.Context
}

// NewConfigurator creates a new Configurator and sets the provided
// configuration. If logger is nil, the Configurator uses slog.Default.
func NewConfigurator(config *Config, logger *slog.Logger) (*Configurator, error) {
	if logger == nil {
		logger = slog.Default()
	}

	c := &Configurator{
		logger:               logging.Named(logger, logging.TLSUtil),
		logCtx:               context.Background(),
		peerDatacenterUseTLS: map[string]bool{},
	}
	err := c.Update(config)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ManualCAPems returns the current CAs of the internal RPC protocol in PEM
// format. The auto-config/auto-encrypt endpoints use it.
func (c *Configurator) ManualCAPems() []string {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.internalRPC.manualCAPEMs
}

// GRPCManualCAPems returns the currently loaded CAs for the gRPC in PEM format.
func (c *Configurator) GRPCManualCAPems() []string {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.grpc.manualCAPEMs
}

// Update changes the internal configuration that makes each
// *tls.Config.
// This function gets a write lock because it writes the new config.
func (c *Configurator) Update(config *Config) error {
	assert.That(config != nil, "the caller gives a TLS configuration")
	// Keep a copy, so that a later change of the caller does not change the
	// configurator.
	base := *config

	c.lock.Lock()
	defer c.lock.Unlock()

	grpc, err := c.loadProtocolConfig(base.AutoTLS, &base.GRPC)
	if err != nil {
		return err
	}

	https, err := c.loadProtocolConfig(base.AutoTLS, &base.HTTPS)
	if err != nil {
		return err
	}

	internalRPC, err := c.loadProtocolConfig(base.AutoTLS, &base.InternalRPC)
	if err != nil {
		return err
	}

	c.base = &base
	c.grpc = *grpc
	c.https = *https
	c.internalRPC = *internalRPC

	atomic.AddUint64(&c.version, 1)
	c.log("Update")
	return nil
}

// loadProtocolConfig loads the certificates etc. for a given ProtocolConfig
// and validates them.
func (c *Configurator) loadProtocolConfig(autoTLS bool, pc *ProtocolConfig) (*protocolConfig, error) {
	cert, err := loadKeyPair(pc.CertFile, pc.KeyFile)
	if err != nil {
		return nil, err
	}
	pems, err := LoadCAs(pc.CAFile, pc.CAPath)
	if err != nil {
		return nil, err
	}
	manualPool, err := newX509CertPool(pems)
	if err != nil {
		return nil, err
	}
	combinedPool, err := newX509CertPool(pems, c.autoTLS.connectCAPems, c.autoTLS.extraCAPems)
	if err != nil {
		return nil, err
	}

	if pc.VerifyIncoming {
		// For a secure operation, auto-config and auto-encrypt must verify the
		// connection from the client to the server. To verify the certificate of the
		// server, the client must already have CA certs. The two features can send
		// more CA certificates to verify the connections that come in. But without
		// CA certificates in the initial configuration, the two features cannot
		// start. So no CA certificates is an error.
		if combinedPool == nil {
			return nil, fmt.Errorf("VerifyIncoming set but no CA certificates were provided")
		}

		// The APIs that accept connections use the auto_encrypt/auto_config cert for
		// TLS if it is available. So the check here makes sure that one of those two
		// features is on, or that the configuration gives a certificate and a key.
		if cert == nil && !autoTLS {
			return nil, fmt.Errorf("VerifyIncoming requires either a Cert and Key pair in the configuration file, or auto_encrypt/auto_config be enabled")
		}
	}

	// Make sure that we have a CA if VerifyOutgoing is on.
	if pc.VerifyOutgoing && combinedPool == nil {
		return nil, fmt.Errorf("VerifyOutgoing set but no CA certificates were provided")
	}

	cipherSuites, err := cipherSuiteLookup(pc.CipherSuites)
	if err != nil {
		return nil, err
	}

	return &protocolConfig{
		cert:           cert,
		manualCAPEMs:   pems,
		manualCAPool:   manualPool,
		combinedCAPool: combinedPool,
		useAutoCert:    pc.UseAutoCert,
		cipherSuites:   cipherSuites,
	}, nil
}

// UpdateAutoTLSCA updates the autoEncrypt.caPems. The server calls it, so that
// it can accept TLS connections with TLS certificates.
// A client calls it when it finds that the CA changed.
func (c *Configurator) UpdateAutoTLSCA(connectCAPems []string) error {
	c.lock.Lock()
	defer c.lock.Unlock()

	makePool := func(l protocolConfig) (*x509.CertPool, error) {
		return newX509CertPool(l.manualCAPEMs, c.autoTLS.extraCAPems, connectCAPems)
	}

	// Make all of the pools first, before we set a field. Then, if one of them
	// fails, no change is half applied.
	internalRPCPool, err := makePool(c.internalRPC)
	if err != nil {
		return err
	}
	grpcPool, err := makePool(c.grpc)
	if err != nil {
		return err
	}
	httpsPool, err := makePool(c.https)
	if err != nil {
		return err
	}

	c.autoTLS.connectCAPems = connectCAPems
	c.internalRPC.combinedCAPool = internalRPCPool
	c.grpc.combinedCAPool = grpcPool
	c.https.combinedCAPool = httpsPool

	atomic.AddUint64(&c.version, 1)
	c.log("UpdateAutoTLSCA")
	return nil
}

// UpdateAutoTLSCert receives the updated automatically-provisioned certificate.
func (c *Configurator) UpdateAutoTLSCert(pub, priv string) error {
	cert, err := tls.X509KeyPair([]byte(pub), []byte(priv))
	if err != nil {
		return fmt.Errorf("failed to load cert/key pair: %w", err)
	}

	c.lock.Lock()
	defer c.lock.Unlock()

	c.autoTLS.cert = &cert
	atomic.AddUint64(&c.version, 1)
	c.log("UpdateAutoTLSCert")
	return nil
}

// UpdateAutoTLSPeeringServerName receives the updated automatically-provisioned certificate.
func (c *Configurator) UpdateAutoTLSPeeringServerName(name string) {
	c.lock.Lock()
	defer c.lock.Unlock()

	c.autoTLS.peeringServerName = name
	atomic.AddUint64(&c.version, 1)
	c.log("UpdateAutoTLSPeeringServerName")
}

// UpdateAutoTLS receives updates from Auto-Config. Only the client agents call
// it.
func (c *Configurator) UpdateAutoTLS(manualCAPems, connectCAPems []string, pub, priv string, verifyServerHostname bool) error {
	cert, err := tls.X509KeyPair([]byte(pub), []byte(priv))
	if err != nil {
		return fmt.Errorf("failed to load cert/key pair: %w", err)
	}

	c.lock.Lock()
	defer c.lock.Unlock()

	makePool := func(l protocolConfig) (*x509.CertPool, error) {
		return newX509CertPool(l.manualCAPEMs, manualCAPems, connectCAPems)
	}

	// Make all of the pools first, before we set a field. Then, if one of them
	// fails, no change is half applied.
	internalRPCPool, err := makePool(c.internalRPC)
	if err != nil {
		return err
	}
	grpcPool, err := makePool(c.grpc)
	if err != nil {
		return err
	}
	httpsPool, err := makePool(c.https)
	if err != nil {
		return err
	}

	c.autoTLS.extraCAPems = manualCAPems
	c.autoTLS.connectCAPems = connectCAPems
	c.autoTLS.cert = &cert
	c.autoTLS.verifyServerHostname = verifyServerHostname
	c.internalRPC.combinedCAPool = internalRPCPool
	c.grpc.combinedCAPool = grpcPool
	c.https.combinedCAPool = httpsPool

	atomic.AddUint64(&c.version, 1)
	c.log("UpdateAutoTLS")
	return nil
}

// UpdateAreaPeerDatacenterUseTLS records if a peer datacenter of a network
// area uses TLS.
func (c *Configurator) UpdateAreaPeerDatacenterUseTLS(peerDatacenter string, useTLS bool) {
	c.lock.Lock()
	defer c.lock.Unlock()
	atomic.AddUint64(&c.version, 1)
	c.log("UpdateAreaPeerDatacenterUseTLS")
	c.peerDatacenterUseTLS[peerDatacenter] = useTLS
}

func (c *Configurator) getAreaForPeerDatacenterUseTLS(peerDatacenter string) bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	if v, ok := c.peerDatacenterUseTLS[peerDatacenter]; ok {
		return v
	}
	return true
}

// Base returns a copy of the current configuration.
func (c *Configurator) Base() Config {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return *c.base
}

// newX509CertPool loads all the groups of PEM encoded certificates into a
// single x509.CertPool.
//
// The groups argument is a varargs of slices, so that callers do not append
// slices together. Sometimes append changes the array under the first slice
// that it gets. Such bugs are hard to find. The varargs of slices prevent
// them.
func newX509CertPool(groups ...[]string) (*x509.CertPool, error) {
	var haveCerts bool
	pool := x509.NewCertPool()
	for _, group := range groups {
		for _, pem := range group {
			if !pool.AppendCertsFromPEM([]byte(pem)) {
				return nil, fmt.Errorf("failed to parse PEM %s", pem)
			}
			if pem != "" {
				haveCerts = true
			}
		}
	}
	if !haveCerts {
		return nil, nil
	}
	return pool, nil
}

func loadKeyPair(certFile, keyFile string) (*tls.Certificate, error) {
	if certFile == "" || keyFile == "" {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load cert/key pair: %w", err)
	}
	return &cert, nil
}

// LoadCAs reads the PEM CA certificates from caFile or, if caFile is empty,
// from each file under caPath. It returns nil if both are empty.
func LoadCAs(caFile, caPath string) ([]string, error) {
	switch {
	case caFile != "":
		pem, err := readCAFile(caFile)
		if err != nil {
			return []string{}, err
		}
		return []string{pem}, nil
	case caPath != "":
		return loadCAPath(caPath)
	default:
		return nil, nil
	}
}

// loadCAPath reads the PEM CA certificates from each file under caPath.
func loadCAPath(caPath string) ([]string, error) {
	pems := []string{}
	err := filepath.Walk(caPath, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		pem, readErr := readCAFile(path)
		if readErr != nil {
			return readErr
		}
		pems = append(pems, pem)
		return nil
	})
	if err != nil {
		return pems, err
	}
	if len(pems) == 0 {
		return pems, fmt.Errorf("error loading from CAPath: no CAs found")
	}
	return pems, nil
}

// readCAFile reads one PEM CA file.
func readCAFile(path string) (string, error) {
	pem, err := os.ReadFile(path) //nolint:gosec // G304: the operator gives the CA path in the configuration.
	if err != nil {
		return "", fmt.Errorf("error loading from %s: %w", path, err)
	}
	return string(pem), nil
}

// internalRPCTLSConfig generates a *tls.Config for the internal RPC protocol.
//
// This function acquires a read lock because it reads from the config.
func (c *Configurator) internalRPCTLSConfig(verifyIncoming bool) *tls.Config {
	c.lock.RLock()
	defer c.lock.RUnlock()

	config := c.commonTLSConfig(
		&c.internalRPC,
		&c.base.InternalRPC,
		verifyIncoming,
	)
	// wrapTLSClient verifies the CA chain itself when the hostname check is off.
	config.InsecureSkipVerify = !c.base.InternalRPC.VerifyServerHostname //nolint:gosec // G402: see the comment above.

	return config
}

// commonTLSConfig makes a *tls.Config from the base configuration of the
// Configurator. An additional flag tells if the config is for TLS
// connections that come in.
func (c *Configurator) commonTLSConfig(current *protocolConfig, cfg *ProtocolConfig, verifyIncoming bool) *tls.Config {
	// The closures below keep a copy. Update can change the fields of the
	// configurator later.
	state := *current
	var tlsConfig tls.Config

	// Set the cipher suites. loadProtocolConfig validated them.
	if len(state.cipherSuites) != 0 {
		tlsConfig.CipherSuites = state.cipherSuites
	}

	// The agent calls GetCertificate when it is the server of a client
	// request. Use the cert of the configuration first. Also accept the
	// autoEncrypt cert, so that a client without a cert in its
	// configuration can encrypt the connections that come in.
	tlsConfig.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		if state.cert != nil {
			return state.cert, nil
		}
		return c.autoTLS.cert, nil
	}

	// The agent calls GetClientCertificate when it is a client and a
	// server asks for a certificate. Return the autoEncrypt certificate if
	// there is one. If not, return the cert of the configuration.
	tlsConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		cert := state.cert

		// In the general case we only prefer to dial out with the autoTLS cert if we are a client.
		// The server's autoTLS cert is exclusively for peering control plane traffic.
		if !c.base.ServerMode && c.autoTLS.cert != nil {
			cert = c.autoTLS.cert
		}

		if cert == nil {
			// The return value MUST not be nil. TLS reads an empty certificate as
			// no client certificate.
			cert = &tls.Certificate{}
		}

		return cert, nil
	}

	tlsConfig.ClientCAs = state.combinedCAPool
	tlsConfig.RootCAs = state.combinedCAPool

	// No error check is necessary here. The agent config builder reads "" or a
	// nil value as TLSVersionAuto, and goTLSVersion maps TLSVersionAuto to TLS
	// 1.2. Also, the initial check makes sure that a given version is valid.
	tlsConfig.MinVersion = goTLSVersion(cfg.TLSMinVersion)

	// Set ClientAuth if necessary
	if verifyIncoming {
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return &tlsConfig
}

// Cert returns the certificate used for connections on the internal RPC protocol.
//
// This function acquires a read lock because it reads from the config.
func (c *Configurator) Cert() *tls.Certificate {
	c.lock.RLock()
	defer c.lock.RUnlock()
	cert := c.internalRPC.cert
	if cert == nil {
		cert = c.autoTLS.cert
	}
	return cert
}

// GRPCServerUseTLS tells if (external) gRPC has a TLS certificate, from the
// configuration or from auto-config/auto-encrypt, and auto-encrypt does not
// turn off TLS for gRPC.
//
// This function gets a read lock because it reads from the config.
func (c *Configurator) GRPCServerUseTLS() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.grpc.cert != nil || (c.grpc.useAutoCert && c.autoTLS.cert != nil)
}

// VerifyIncomingRPC returns true if we must verify the connections that come
// in to the internal RPC protocol.
func (c *Configurator) VerifyIncomingRPC() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.base.InternalRPC.VerifyIncoming
}

// This function acquires a read lock because it reads from the config.
func (c *Configurator) outgoingRPCTLSEnabled() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()

	// use TLS if AutoEncrypt or VerifyOutgoing is on.
	return c.base.AutoTLS || c.base.InternalRPC.VerifyOutgoing
}

// MutualTLSCapable returns true if Configurator has a CA and a local TL
// certificate configured on the internal RPC protocol.
func (c *Configurator) MutualTLSCapable() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.internalRPC.combinedCAPool != nil && (c.autoTLS.cert != nil || c.internalRPC.cert != nil)
}

// This function acquires a read lock because it reads from the config.
func (c *Configurator) verifyOutgoing() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()

	// If AutoEncryptTLS is on and there is a CA, then verify the
	// connections that go out.
	if c.base.AutoTLS && c.internalRPC.combinedCAPool != nil {
		return true
	}

	return c.base.InternalRPC.VerifyOutgoing
}

// ServerSNI returns the SNI name of a server node in a datacenter.
//
// This function gets a read lock because it reads from the config.
func (c *Configurator) ServerSNI(dc, nodeName string) string {
	// Remove the '.' at the end of the domain, if there is one.
	domain := strings.TrimSuffix(c.domain(), ".")

	if nodeName == "" || nodeName == "*" {
		return "server." + dc + "." + domain
	}

	return nodeName + ".server." + dc + "." + domain
}

// This function acquires a read lock because it reads from the config.
func (c *Configurator) domain() string {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.base.Domain
}

// This function acquires a read lock because it reads from the config.
func (c *Configurator) serverNameOrNodeName() string {
	c.lock.RLock()
	defer c.lock.RUnlock()
	if c.base.ServerName != "" {
		return c.base.ServerName
	}
	return c.base.NodeName
}

// VerifyServerHostname tells if the agent verifies the hostname of the
// servers.
//
// This function gets a read lock because it reads from the config.
func (c *Configurator) VerifyServerHostname() bool {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.base.InternalRPC.VerifyServerHostname || c.autoTLS.verifyServerHostname
}

// AutoConfigTLSSettings makes the pbconfig.TLS that the servers return in the
// auto-config endpoint.
func (c *Configurator) AutoConfigTLSSettings() (*pbconfig.TLS, error) {
	c.lock.RLock()
	defer c.lock.RUnlock()

	cfg := c.base.InternalRPC

	cipherString, err := CipherString(cfg.CipherSuites)
	if err != nil {
		return nil, err
	}

	return &pbconfig.TLS{
		VerifyOutgoing:       cfg.VerifyOutgoing,
		VerifyServerHostname: cfg.VerifyServerHostname || c.autoTLS.verifyServerHostname,
		MinVersion:           types.ConsulAutoConfigTLSVersionStrings[cfg.TLSMinVersion],
		CipherSuites:         cipherString,
	}, nil
}

// IncomingGRPCConfig makes a *tls.Config for the external (e.g. xDS) GRPC
// connections that come in.
//
// This function gets a read lock because it reads from the config.
//
// semscope: allow(NASA-P10-01) GetConfigForClient calls this method again at each handshake, so that a new TLS configuration applies at once.
func (c *Configurator) IncomingGRPCConfig() *tls.Config {
	c.log("IncomingGRPConfig")

	c.lock.RLock()
	defer c.lock.RUnlock()

	config := c.commonTLSConfig(
		&c.grpc,
		&c.base.GRPC,
		c.base.GRPC.VerifyIncoming,
	)
	config.GetConfigForClient = func(info *tls.ClientHelloInfo) (*tls.Config, error) {
		conf := c.IncomingGRPCConfig()
		// Do not make mutualTLS necessary for the peering SNI entries. A peering
		// connection cannot give an mTLS cert when it starts. This bypass is safe only
		// because the `grpc-middleware.AuthInterceptor` limits the endpoints that a
		// client can call when the peering SNI is present.
		if c.autoTLS.peeringServerName != "" && info.ServerName == c.autoTLS.peeringServerName {
			conf.ClientAuth = tls.NoClientCert
		}
		return conf, nil
	}
	config.GetCertificate = func(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if c.autoTLS.peeringServerName != "" && info.ServerName == c.autoTLS.peeringServerName {
			// For peering control plane traffic, use only the internal certificate.
			// For all other traffic, it is a fallback if the configuration gives no certificate.
			return c.autoTLS.cert, nil
		}

		if c.grpc.cert != nil {
			return c.grpc.cert, nil
		}
		return c.autoTLS.cert, nil
	}
	return config
}

// IncomingRPCConfig makes a *tls.Config for the RPC connections that come in.
//
// semscope: allow(NASA-P10-01) GetConfigForClient calls this method again at each handshake, so that a new TLS configuration applies at once.
func (c *Configurator) IncomingRPCConfig() *tls.Config {
	c.log("IncomingRPCConfig")
	config := c.internalRPCTLSConfig(c.base.InternalRPC.VerifyIncoming)
	config.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return c.IncomingRPCConfig(), nil
	}
	return config
}

// IncomingALPNRPCConfig makes a *tls.Config for the RPC connections that
// come in with TLS and ALPN, not with the older byte-prefixed protocol.
//
// semscope: allow(NASA-P10-01) GetConfigForClient calls this method again at each handshake, so that a new TLS configuration applies at once.
func (c *Configurator) IncomingALPNRPCConfig(alpnProtos []string) *tls.Config {
	c.log("IncomingALPNRPCConfig")
	// Mesh gateways can indirectly show ALPN-RPC to the internet, so we make
	// mTLS and a full check of the server name necessary.
	config := c.internalRPCTLSConfig(true)
	config.InsecureSkipVerify = false

	config.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return c.IncomingALPNRPCConfig(alpnProtos), nil
	}
	config.NextProtos = alpnProtos
	return config
}

// IncomingInsecureRPCConfig does not verify the connections that come in, also
// if the configuration tells it to. Only the insecure RPC server of the servers
// uses it. Now that server accepts only the AutoEncrypt.Sign call. That can be
// the only use case.
//
// semscope: allow(NASA-P10-01) GetConfigForClient calls this method again at each handshake, so that a new TLS configuration applies at once.
func (c *Configurator) IncomingInsecureRPCConfig() *tls.Config {
	c.log("IncomingInsecureRPCConfig")
	config := c.internalRPCTLSConfig(false)
	config.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return c.IncomingInsecureRPCConfig(), nil
	}
	return config
}

// IncomingHTTPSConfig makes a *tls.Config for the HTTPS connections that come in.
//
// semscope: allow(NASA-P10-01) GetConfigForClient calls this method again at each handshake, so that a new TLS configuration applies at once.
func (c *Configurator) IncomingHTTPSConfig() *tls.Config {
	c.log("IncomingHTTPSConfig")

	c.lock.RLock()
	defer c.lock.RUnlock()

	config := c.commonTLSConfig(
		&c.https,
		&c.base.HTTPS,
		c.base.HTTPS.VerifyIncoming,
	)
	config.NextProtos = []string{"h2", "http/1.1"}
	config.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return c.IncomingHTTPSConfig(), nil
	}
	return config
}

// OutgoingTLSConfigForCheck makes a *tls.Config for the TLS connections of the
// checks. It is a separate function, because the checks have extra flags:
// EnableAgentTLSForChecks and InsecureSkipVerify.
func (c *Configurator) OutgoingTLSConfigForCheck(skipVerify bool, serverName string) *tls.Config {
	c.log("OutgoingTLSConfigForCheck")

	c.lock.RLock()
	useAgentTLS := c.base.EnableAgentTLSForChecks
	c.lock.RUnlock()

	if !useAgentTLS {
		return &tls.Config{
			InsecureSkipVerify: skipVerify, //nolint:gosec // G402: the check configuration selects it.
			ServerName:         serverName,
		}
	}

	// An empty server name is correct. Then net/http, tls.Dial and gRPC use
	// the host of the check, and not the node name of the agent.
	config := c.internalRPCTLSConfig(false)
	config.InsecureSkipVerify = skipVerify //nolint:gosec // G402: the check configuration selects it.
	config.ServerName = serverName

	return config
}

// OutgoingRPCConfig makes a *tls.Config for the internal RPC connections
// that go out. If there is a CA or VerifyOutgoing is on, it returns a
// *tls.Config. If not, it returns nil, and the agent does not use TLS.
func (c *Configurator) OutgoingRPCConfig() *tls.Config {
	c.log("OutgoingRPCConfig")
	if !c.outgoingRPCTLSEnabled() {
		return nil
	}
	return c.internalRPCTLSConfig(false)
}

// outgoingALPNRPCConfig makes a *tls.Config for the RPC connections that go
// out with TLS and ALPN, not with the older byte-prefixed protocol. If there
// is a CA or VerifyOutgoing is on, it returns a *tls.Config. If not, it
// returns nil, and the agent does not use ALPN-RPC.
func (c *Configurator) outgoingALPNRPCConfig() *tls.Config {
	c.log("outgoingALPNRPCConfig")
	if !c.MutualTLSCapable() {
		return nil // Later the call fails, because ALPN-RPC needs TLS.
	}

	// Mesh gateways can indirectly show ALPN-RPC to the internet, so we make
	// mTLS and a full check of the server name necessary.
	config := c.internalRPCTLSConfig(true)
	config.InsecureSkipVerify = false
	return config
}

// OutgoingRPCWrapper puts the result of OutgoingRPCConfig in a DCWrapper. It
// selects if the wrapper verifies the server hostname.
func (c *Configurator) OutgoingRPCWrapper() DCWrapper {
	c.log("OutgoingRPCWrapper")

	// Generate the wrapper based on dc
	return func(dc string, conn net.Conn) (net.Conn, error) {
		if c.UseTLS(dc) {
			return c.wrapTLSClient(dc, conn)
		}
		return conn, nil
	}
}

// UseTLS returns true if the RPC requests that go out must use TLS (from
// VerifyOutgoing or AutoTLS), and the target DC supports TLS.
func (c *Configurator) UseTLS(dc string) bool {
	return c.outgoingRPCTLSEnabled() && c.getAreaForPeerDatacenterUseTLS(dc)
}

// OutgoingALPNRPCWrapper puts the result of outgoingALPNRPCConfig in an
// ALPNWrapper. It sets all of the ALPN parts.
func (c *Configurator) OutgoingALPNRPCWrapper() ALPNWrapper {
	c.log("OutgoingALPNRPCWrapper")
	if !c.MutualTLSCapable() {
		return nil
	}

	return c.wrapALPNTLSClient
}

// AutoEncryptCert returns the TLS certificate received from auto-encrypt.
func (c *Configurator) AutoEncryptCert() *x509.Certificate {
	c.lock.RLock()
	defer c.lock.RUnlock()
	tlsCert := c.autoTLS.cert
	if tlsCert == nil || tlsCert.Certificate == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(tlsCert.Certificate[0])
	if err != nil {
		return nil
	}
	return cert
}

// PeeringServerName returns the server name of the peering control plane.
func (c *Configurator) PeeringServerName() string {
	c.lock.RLock()
	defer c.lock.RUnlock()
	return c.autoTLS.peeringServerName
}

func (c *Configurator) log(name string) {
	if c.logger != nil {
		logging.Trace(c.logCtx, c.logger, name, "version", atomic.LoadUint64(&c.version))
	}
}

// wrapTLSClient puts a net.Conn in a client tls connection, and does
// the additional checks that are necessary.
//
// Since go 1.3, crypto/tls does no certificate check, or a full check
// that includes the DNS name of the peer. We want to make sure that a
// known CA signed the certificate. But the node names are not DNS names,
// so we do not verify the certificate DNS names. Go 1.3 does not
// support this mode now, so we do it here.
func (c *Configurator) wrapTLSClient(dc string, conn net.Conn) (net.Conn, error) {
	config := c.OutgoingRPCConfig()
	verifyServerHostname := c.VerifyServerHostname()
	verifyOutgoing := c.verifyOutgoing()
	domain := c.domain()

	if verifyServerHostname {
		// Remove the '.' at the end of the domain, if there is one.
		domain = strings.TrimSuffix(domain, ".")
		config.ServerName = "server." + dc + "." + domain
	}
	tlsConn := tls.Client(conn, config)

	// If crypto/tls does the check, we do not do our own
	// check.
	if !config.InsecureSkipVerify {
		return tlsConn, nil
	}

	// If the check is off, do not do it.
	if !verifyOutgoing {
		return tlsConn, nil
	}

	err := tlsConn.HandshakeContext(context.Background())
	if err != nil {
		return nil, closeAfterError(tlsConn, err)
	}

	// This code is a small change of the doFullHandshake
	// method in crypto/tls's handshake_client.go.
	opts := x509.VerifyOptions{
		Roots:         config.RootCAs,
		CurrentTime:   time.Now(),
		DNSName:       "",
		Intermediates: x509.NewCertPool(),
	}

	cs := tlsConn.ConnectionState()
	for _, cert := range cs.PeerCertificates[1:] {
		opts.Intermediates.AddCert(cert)
	}
	_, err = cs.PeerCertificates[0].Verify(opts)
	if err != nil {
		return nil, closeAfterError(tlsConn, err)
	}

	return tlsConn, err
}

// wrapALPNTLSClient puts a net.Conn in a client tls connection for secure
// ALPN-RPC, and does the additional checks that are necessary.
func (c *Configurator) wrapALPNTLSClient(dc, nodeName, alpnProto string, conn net.Conn) (net.Conn, error) {
	switch {
	case dc == "":
		return nil, fmt.Errorf("cannot dial using ALPN-RPC without a target datacenter")
	case nodeName == "":
		return nil, fmt.Errorf("cannot dial using ALPN-RPC without a target node")
	case alpnProto == "":
		return nil, fmt.Errorf("cannot dial using ALPN-RPC without a target alpn protocol")
	}

	config := c.outgoingALPNRPCConfig()
	if config == nil {
		return nil, fmt.Errorf("cannot dial via a mesh gateway when outgoing TLS is disabled")
	}

	// Mesh gateways can indirectly show ALPN-RPC to the internet, so we make
	// mTLS and a full check of the hostname necessary. This sets
	// verify_server_hostname and verify_outgoing to true.

	config.ServerName = c.ServerSNI(dc, nodeName)
	config.NextProtos = []string{alpnProto}

	tlsConn := tls.Client(conn, config)

	// NOTE: For a good handshake, the server must have a key and a cert
	// for "<nodename>.server.<datacenter>.<domain>" or
	// "*.server.<datacenter>.<domain>". It must also have the
	// "server.<datacenter>.<domain>" cert that standard TLS RPC needs.
	if err := tlsConn.HandshakeContext(context.Background()); err != nil {
		return nil, closeAfterError(tlsConn, err)
	}

	return tlsConn, nil
}

// TLSConn is a connection that has a TLS connection state.
type TLSConn interface {
	ConnectionState() tls.ConnectionState
}

// AuthorizeServerConn makes sure that a server in the same datacenter starts
// the connection.
//
// To check the identity of the connection, it verifies two things. The Agent
// TLS CA signed the certificate of the peer. The certificate has a DNSName
// that matches the local ServerSNI name.
//
// Note: it does this check only if VerifyServerHostname and VerifyIncomingRPC
// are both on. If not, it does no authorization.
func (c *Configurator) AuthorizeServerConn(dc string, conn TLSConn) error {
	if !c.VerifyIncomingRPC() || !c.VerifyServerHostname() {
		return nil
	}

	c.lock.RLock()
	caPool := c.internalRPC.manualCAPool
	c.lock.RUnlock()

	expected := c.ServerSNI(dc, "")
	cs := conn.ConnectionState()
	var errs error
	for _, chain := range cs.VerifiedChains {
		if len(chain) == 0 {
			continue
		}
		opts := x509.VerifyOptions{
			DNSName:       expected,
			Intermediates: x509.NewCertPool(),
			Roots:         caPool,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		for _, cert := range cs.PeerCertificates[1:] {
			opts.Intermediates.AddCert(cert)
		}
		_, err := cs.PeerCertificates[0].Verify(opts)
		if err == nil {
			return nil
		}
		errs = multierror.Append(errs, err)
	}
	if errs == nil {
		errs = fmt.Errorf("no verified chains")
	}
	return fmt.Errorf("AuthorizeServerConn failed certificate validation for certificate with a SAN.DNSName of %v: %w", expected, errs)
}

// NOTE: also add each new cipher suite in types/tls.go.
// TODO: can this go into types/tls.go? Can types/tls.go import the Go tls
// package?
//
// goTLSCipherSuite returns the Go internal value of a cipher suite, and
// false for a cipher suite that it does not know.
func goTLSCipherSuite(c types.TLSCipherSuite) (uint16, bool) {
	switch c {
	case types.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256:
		return tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256, true
	case types.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA:
		return tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA, true
	case types.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256:
		return tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, true
	case types.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA:
		return tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA, true
	case types.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384:
		return tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, true
	case types.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256:
		return tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256, true
	case types.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA:
		return tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA, true
	case types.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256:
		return tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, true
	case types.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA:
		return tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA, true
	case types.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384:
		return tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384, true
	default:
		return 0, false
	}
}

func cipherSuiteLookup(ciphers []types.TLSCipherSuite) ([]uint16, error) {
	suites := []uint16{}

	if len(ciphers) == 0 {
		return []uint16{}, nil
	}

	for _, cipher := range ciphers {
		if v, ok := goTLSCipherSuite(cipher); ok {
			suites = append(suites, v)
		} else {
			return suites, fmt.Errorf("unsupported cipher %q", cipher)
		}
	}

	return suites, nil
}

// CipherString performs the inverse operation of types.ParseCiphers
func CipherString(ciphers []types.TLSCipherSuite) (string, error) {
	err := types.ValidateConsulAgentCipherSuites(ciphers)
	if err != nil {
		return "", err
	}

	cipherStrings := make([]string, len(ciphers))
	for i, cipher := range ciphers {
		cipherStrings[i] = string(cipher)
	}

	return strings.Join(cipherStrings, ","), nil
}

// closeAfterError closes a connection after an error and returns the error.
// It joins the close error only if there is one, so that the caller can
// still check the type of err.
func closeAfterError(conn net.Conn, err error) error {
	if closeErr := conn.Close(); closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return err
}
