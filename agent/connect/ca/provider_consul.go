// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
)

// CertificateTimeDriftBuffer is the time between NotBefore of a signed
// intermediate and now, because the clocks of the servers can drift.
//
// semscope: allow(NASA-P10-06) the leader tests in agent/consul set it to 0
var CertificateTimeDriftBuffer = time.Minute //nolint:gochecknoglobals // The leader tests in agent/consul set it to 0.

// ErrNotInitialized tells that the provider has no CA yet.
//
// semscope: allow(NASA-P10-06) callers compare errors with this sentinel value
var ErrNotInitialized = errors.New("provider not initialized")

// pemTypeCertificate is the PEM block type of a certificate.
const pemTypeCertificate = "CERTIFICATE"

// ConsulProvider is the built-in CA provider. It keeps its keys and
// certificates in the state store.
type ConsulProvider struct {
	Delegate ConsulProviderStateDelegate

	config    *structs.ConsulCAProviderConfig
	id        string
	clusterID string
	isPrimary bool
	spiffeID  *connect.SpiffeIDSigning
	logger    hclog.Logger

	// Only the tests use testState. They test how the leader processes providers
	// that keep state. The Consul provider keeps its own state directly in the
	// FSM, because it is secret (root private keys), not only metadata.
	// A full mock provider can keep this out of the server code. But the real
	// config must configure it too, and it needs much more test code for the
	// same function.
	testState map[string]string

	// mu makes sure that two signs do not use the same serial number.
	mu sync.Mutex
}

// semscope: allow(NASA-P10-06) a compile-time check that ConsulProvider is a Provider
var _ Provider = (*ConsulProvider)(nil)

// NewConsulProvider returns a new ConsulProvider that is ready for use.
func NewConsulProvider(delegate ConsulProviderStateDelegate, logger hclog.Logger) *ConsulProvider {
	return &ConsulProvider{Delegate: delegate, logger: logger}
}

// ConsulProviderStateDelegate reads and writes the provider state in the
// state store.
type ConsulProviderStateDelegate interface {
	ProviderState(id string) (*structs.CAConsulProviderState, error)
	ApplyCARequest(*structs.CARequest) (interface{}, error)
}

func hexStringHash(input string) string {
	hash := sha256.Sum256([]byte(input))
	return connect.HexString(hash[:])
}

// Configure sets up the provider with the given configuration.
func (c *ConsulProvider) Configure(cfg ProviderConfig) error { //nolint:gocritic // hugeParam: Configure implements Provider.
	// Parse the raw config and update our ID.
	config, err := ParseConsulCAConfig(cfg.RawConfig)
	if err != nil {
		return err
	}
	c.config = config
	c.id = hexStringHash(fmt.Sprintf("%s,%s,%s,%d,%v", config.PrivateKey, config.RootCert, config.PrivateKeyType, config.PrivateKeyBits, cfg.IsPrimary))
	c.clusterID = cfg.ClusterID
	c.isPrimary = cfg.IsPrimary
	c.spiffeID = connect.SpiffeIDSigningForCluster(c.clusterID)

	// Keep the test state for the state tests. See the testState doc.
	c.parseTestState(cfg.RawConfig, cfg.State)

	// Exit early if the state store has an entry for this provider's config.
	providerState, err := c.Delegate.ProviderState(c.id)
	if err != nil {
		return err
	}

	if providerState != nil {
		return nil
	}

	migrated, err := c.migrateOldProviderState(config, cfg.IsPrimary)
	if err != nil || migrated {
		return err
	}

	args := &structs.CARequest{
		Op:            structs.CAOpSetProviderState,
		ProviderState: &structs.CAConsulProviderState{ID: c.id},
	}
	if _, err := c.Delegate.ApplyCARequest(args); err != nil {
		return err
	}

	c.logger.Debug("consul CA provider configured", "id", c.id, "is_primary", c.isPrimary)

	return nil
}

// migrateOldProviderState moves a provider state with an old ID to the new
// ID. It returns true if it found such a state.
func (c *ConsulProvider) migrateOldProviderState(config *structs.ConsulCAProviderConfig, isPrimary bool) (bool, error) {
	oldIDs := []string{
		hexStringHash(fmt.Sprintf("%s,%s,%v", config.PrivateKey, config.RootCert, isPrimary)),
		fmt.Sprintf("%s,%s", config.PrivateKey, config.RootCert),
	}

	// Check if there are any entries with old ID schemes.
	for _, oldID := range oldIDs {
		providerState, err := c.Delegate.ProviderState(oldID)
		if err != nil {
			return false, err
		}
		if providerState == nil {
			continue
		}

		// Found an entry with the old ID, so update it to the new ID and
		// delete the old entry.
		newState := *providerState
		newState.ID = c.id
		createReq := &structs.CARequest{
			Op:            structs.CAOpSetProviderState,
			ProviderState: &newState,
		}
		if _, err := c.Delegate.ApplyCARequest(createReq); err != nil {
			return false, err
		}

		deleteReq := &structs.CARequest{
			Op:            structs.CAOpDeleteProviderState,
			ProviderState: providerState,
		}
		if _, err := c.Delegate.ApplyCARequest(deleteReq); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// State implements Provider. The Consul provider stores all its state in raft,
// but in a separate table that it manages itself. So this does nothing. The
// method only returns testState. With it, the tests can verify the state
// behavior without a full test mock provider in the server code.
func (c *ConsulProvider) State() (map[string]string, error) {
	return c.testState, nil
}

// GenerateCAChain initializes a new root certificate and private key if needed.
func (c *ConsulProvider) GenerateCAChain() (string, error) {
	providerState, err := c.getState()
	if err != nil {
		return "", err
	}

	if !c.isPrimary {
		return "", fmt.Errorf("provider is not the root certificate authority")
	}
	if providerState.RootCert != "" {
		return providerState.RootCert, nil
	}

	// Generate a private key if needed
	newState := *providerState
	if c.config.PrivateKey == "" {
		_, pk, err := connect.GeneratePrivateKeyWithConfig(c.config.PrivateKeyType, c.config.PrivateKeyBits)
		if err != nil {
			return "", err
		}
		newState.PrivateKey = pk
	} else {
		newState.PrivateKey = c.config.PrivateKey
	}

	// Generate the root CA if necessary
	if c.config.RootCert == "" {
		nextSerial, err := c.incrementAndGetNextSerialNumber()
		if err != nil {
			return "", fmt.Errorf("error computing next serial number: %w", err)
		}

		ca, err := c.generateCA(newState.PrivateKey, nextSerial, c.config.RootCertTTL)
		if err != nil {
			return "", fmt.Errorf("error generating CA: %w", err)
		}
		newState.RootCert = ca
	} else {
		newState.RootCert = c.config.RootCert
	}

	// Write the provider state
	args := &structs.CARequest{
		Op:            structs.CAOpSetProviderState,
		ProviderState: &newState,
	}
	if _, err := c.Delegate.ApplyCARequest(args); err != nil {
		return "", err
	}

	return newState.RootCert, nil
}

// GenerateIntermediateCSR creates a private key and generates a CSR
// for another datacenter's root to sign.
func (c *ConsulProvider) GenerateIntermediateCSR() (csr, opaque string, err error) {
	providerState, err := c.getState()
	if err != nil {
		return "", "", err
	}

	if c.isPrimary {
		return "", "", fmt.Errorf("provider is the root certificate authority, " +
			"cannot generate an intermediate CSR")
	}

	// Create a new private key and CSR.
	signer, pk, err := connect.GeneratePrivateKeyWithConfig(c.config.PrivateKeyType, c.config.PrivateKeyBits)
	if err != nil {
		return "", "", err
	}

	csr, err = connect.CreateCACSR(c.spiffeID, signer)
	if err != nil {
		return "", "", err
	}

	// Write the new provider state to the store.
	newState := *providerState
	newState.PrivateKey = pk
	args := &structs.CARequest{
		Op:            structs.CAOpSetProviderState,
		ProviderState: &newState,
	}
	if _, err := c.Delegate.ApplyCARequest(args); err != nil {
		return "", "", err
	}

	return csr, "", nil
}

// SetIntermediate validates that the given intermediate is for the right private key
// and writes the given intermediate and root certificates to the state.
func (c *ConsulProvider) SetIntermediate(intermediatePEM, rootPEM, _ string) error {
	providerState, err := c.getState()
	if err != nil {
		return err
	}

	if c.isPrimary {
		return fmt.Errorf("cannot set an intermediate using another root in the primary datacenter")
	}

	if err := validateSetIntermediate(intermediatePEM, rootPEM, c.spiffeID); err != nil {
		return err
	}
	if err := validateIntermediateSignedByPrivateKey(intermediatePEM, providerState.PrivateKey); err != nil {
		return err
	}

	// Update the state
	newState := *providerState
	newState.IntermediateCert = intermediatePEM
	newState.RootCert = rootPEM
	args := &structs.CARequest{
		Op:            structs.CAOpSetProviderState,
		ProviderState: &newState,
	}
	if _, err := c.Delegate.ApplyCARequest(args); err != nil {
		return err
	}

	return nil
}

// ActiveLeafSigningCert returns the root cert in the primary datacenter, and
// the intermediate cert in a secondary datacenter.
func (c *ConsulProvider) ActiveLeafSigningCert() (string, error) {
	providerState, err := c.getState()
	if err != nil {
		return "", err
	}

	if c.isPrimary {
		return providerState.RootCert, nil
	}
	return providerState.IntermediateCert, nil
}

// Cleanup removes the state store entry of this provider instance.
func (c *ConsulProvider) Cleanup(_ bool, _ map[string]interface{}) error {
	// The server calls this method only for the last cleanup. So we do not
	// examine a ca config update that changes the cert ttls, but keeps the
	// private key and the root cert. A change of those changes the id field of
	// the provider.
	args := &structs.CARequest{
		Op:            structs.CAOpDeleteProviderState,
		ProviderState: &structs.CAConsulProviderState{ID: c.id},
	}
	if _, err := c.Delegate.ApplyCARequest(args); err != nil {
		return err
	}

	return nil
}

// Sign returns a new certificate for the given SpiffeIDService. The
// current CA signs it.
func (c *ConsulProvider) Sign(csr *x509.CertificateRequest) (string, error) {
	connect.HackSANExtensionForCSR(csr)

	// Lock during the signing so we don't use the same index twice
	// for different cert serial numbers.
	c.mu.Lock()
	defer c.mu.Unlock()

	signer, err := c.leafSigner()
	if err != nil {
		return "", err
	}
	keyID, err := connect.KeyId(signer.Public())
	if err != nil {
		return "", err
	}

	// Create the subjectKeyId for the cert from the csr public key.
	subjectKeyID, err := connect.KeyId(csr.PublicKey)
	if err != nil {
		return "", err
	}

	// Parse the CA cert
	certPEM, err := c.ActiveLeafSigningCert()
	if err != nil {
		return "", err
	}
	caCert, err := connect.ParseCert(certPEM)
	if err != nil {
		return "", fmt.Errorf("error parsing CA cert: %w", err)
	}

	sn, err := c.nextSerialNumber()
	if err != nil {
		return "", err
	}

	// The signed certificate is valid from 1 minute in the past. Then the nodes
	// accept it immediately, also when their clocks are not in sync. A minute is
	// more than the usual clock drift in a DC.
	effectiveNow := time.Now().Add(-1 * time.Minute)
	template := leafTemplate(csr, signer, sn)
	template.NotAfter = effectiveNow.Add(c.config.LeafCertTTL)
	template.NotBefore = effectiveNow
	template.AuthorityKeyId = keyID
	template.SubjectKeyId = subjectKeyID
	return createCertPEM(template, caCert, csr.PublicKey, signer)
}

// leafSigner returns the signer of the provider state. It returns
// ErrNotInitialized if the provider has no private key yet.
func (c *ConsulProvider) leafSigner() (crypto.Signer, error) {
	providerState, err := c.getState()
	if err != nil {
		return nil, err
	}
	if providerState.PrivateKey == "" {
		return nil, ErrNotInitialized
	}
	signer, err := connect.ParseSigner(providerState.PrivateKey)
	if err != nil {
		return nil, err
	}
	if signer == nil {
		return nil, ErrNotInitialized
	}
	return signer, nil
}

// leafTemplate returns the certificate template of a leaf cert for a CSR. The
// caller sets the times and the key IDs.
func leafTemplate(csr *x509.CertificateRequest, signer crypto.Signer, sn *big.Int) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber: sn,
		URIs:         csr.URIs,
		Signature:    csr.Signature,
		// Use the signature algorithm of the CA key that signs. Do not use the
		// algorithm of the CSR signature above, because the leaf can use a
		// different key type.
		SignatureAlgorithm:    connect.SigAlgoForKey(signer),
		PublicKeyAlgorithm:    csr.PublicKeyAlgorithm,
		PublicKey:             csr.PublicKey,
		BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDataEncipherment |
			x509.KeyUsageKeyAgreement |
			x509.KeyUsageDigitalSignature |
			x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
			x509.ExtKeyUsageServerAuth,
		},
		DNSNames:    csr.DNSNames,
		IPAddresses: csr.IPAddresses,
	}
}

// createCertPEM signs the template with the parent and returns the new
// certificate as PEM.
func createCertPEM(template, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) (string, error) {
	bs, err := x509.CreateCertificate(rand.Reader, template, parent, pub, signer)
	if err != nil {
		return "", fmt.Errorf("error generating certificate: %w", err)
	}
	var buf bytes.Buffer
	if err := pem.Encode(&buf, &pem.Block{Type: pemTypeCertificate, Bytes: bs}); err != nil {
		return "", fmt.Errorf("error encoding certificate: %w", err)
	}
	return buf.String(), nil
}

// SignIntermediate validates the CSR. The trust domain in the URI SAN must
// match the local one, and the basic constraints of a CA certificate must be
// correct. It returns a signed CA certificate with a path length constraint of
// 0, so that the certificate cannot sign more CA certs.
func (c *ConsulProvider) SignIntermediate(csr *x509.CertificateRequest) (string, error) {
	providerState, err := c.getState()
	if err != nil {
		return "", err
	}

	err = validateSignIntermediate(csr, c.spiffeID)
	if err != nil {
		return "", err
	}

	// Get the signing private key.
	signer, err := connect.ParseSigner(providerState.PrivateKey)
	if err != nil {
		return "", err
	}
	subjectKeyID, err := connect.KeyId(csr.PublicKey)
	if err != nil {
		return "", err
	}

	// Parse the CA cert
	caCert, err := connect.ParseCert(providerState.RootCert)
	if err != nil {
		return "", fmt.Errorf("error parsing CA cert: %w", err)
	}

	sn, err := c.nextSerialNumber()
	if err != nil {
		return "", err
	}

	// The signed certificate is valid from 1 minute in the past. Then the nodes
	// accept it immediately, also when their clocks are not in sync. A minute is
	// more than the usual clock drift in a DC.
	effectiveNow := time.Now().Add(-1 * CertificateTimeDriftBuffer)
	template := &x509.Certificate{
		SerialNumber:          sn,
		DNSNames:              csr.DNSNames,
		EmailAddresses:        csr.EmailAddresses,
		IPAddresses:           csr.IPAddresses,
		URIs:                  csr.URIs,
		ExtraExtensions:       csr.ExtraExtensions,
		Subject:               csr.Subject,
		Signature:             csr.Signature,
		SignatureAlgorithm:    connect.SigAlgoForKey(signer),
		PublicKeyAlgorithm:    csr.PublicKeyAlgorithm,
		PublicKey:             csr.PublicKey,
		BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign |
			x509.KeyUsageDigitalSignature,
		IsCA:           true,
		MaxPathLenZero: true,
		NotAfter:       effectiveNow.Add(c.config.IntermediateCertTTL),
		NotBefore:      effectiveNow,
		SubjectKeyId:   subjectKeyID,
	}
	return createCertPEM(template, caCert, csr.PublicKey, signer)
}

// CrossSignCA returns the given CA cert signed by the current active root.
func (c *ConsulProvider) CrossSignCA(cert *x509.Certificate) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.config.DisableCrossSigning {
		return "", errors.New("cross-signing disabled")
	}

	// Get the provider state
	providerState, err := c.getState()
	if err != nil {
		return "", err
	}

	privKey, err := connect.ParseSigner(providerState.PrivateKey)
	if err != nil {
		// Do not put the key in the error. The error can go to the logs.
		return "", fmt.Errorf("error parsing private key: %w", err)
	}

	rootCA, err := connect.ParseCert(providerState.RootCert)
	if err != nil {
		return "", err
	}

	keyID, err := connect.KeyId(privKey.Public())
	if err != nil {
		return "", err
	}

	serialNum, err := c.nextSerialNumber()
	if err != nil {
		return "", err
	}

	// Make the cross-sign template from the current root CA
	template := *cert
	template.SerialNumber = serialNum
	template.SignatureAlgorithm = rootCA.SignatureAlgorithm
	template.AuthorityKeyId = keyID

	// The signed certificate is valid from 1 minute in the past. Then the nodes
	// accept it immediately, also when their clocks are not in sync. A minute is
	// more than the usual clock drift in a DC.
	effectiveNow := time.Now().Add(-1 * time.Minute)
	template.NotBefore = effectiveNow
	// The server needs this cross-signed cert only during a rotation, while old
	// leaf certs are in use. They expire in 3 days now, so 7 is safe.
	// TODO(banks): use the leaf expiry time when the configuration can set
	// it.
	template.NotAfter = effectiveNow.AddDate(0, 0, 7)
	return createCertPEM(&template, rootCA, cert.PublicKey, privKey)
}

// SupportsCrossSigning implements Provider
func (c *ConsulProvider) SupportsCrossSigning() (bool, error) {
	return !c.config.DisableCrossSigning, nil
}

// getState returns the current provider state from the state delegate. It
// returns ErrNotInitialized if there is no entry.
func (c *ConsulProvider) getState() (*structs.CAConsulProviderState, error) {
	providerState, err := c.Delegate.ProviderState(c.id)
	if err != nil {
		return nil, err
	}

	if providerState == nil {
		return nil, ErrNotInitialized
	}

	return providerState, nil
}

func (c *ConsulProvider) incrementAndGetNextSerialNumber() (uint64, error) {
	args := &structs.CARequest{
		Op: structs.CAOpIncrementProviderSerialNumber,
	}

	raw, err := c.Delegate.ApplyCARequest(args)
	if err != nil {
		return 0, err
	}
	sn, ok := raw.(uint64)
	if !ok {
		return 0, fmt.Errorf("unexpected serial number type %T", raw)
	}
	return sn, nil
}

// nextSerialNumber returns the next serial number of a new certificate.
func (c *ConsulProvider) nextSerialNumber() (*big.Int, error) {
	next, err := c.incrementAndGetNextSerialNumber()
	if err != nil {
		return nil, fmt.Errorf("error computing next serial number: %w", err)
	}
	return new(big.Int).SetUint64(next), nil
}

// generateCA makes a new root CA with the current private key
func (c *ConsulProvider) generateCA(privateKey string, sn uint64, rootCertTTL time.Duration) (string, error) {
	privKey, err := connect.ParseSigner(privateKey)
	if err != nil {
		// Do not put the key in the error. The error can go to the logs.
		return "", fmt.Errorf("error parsing private key: %w", err)
	}

	// The URI (SPIFFE compatible) for the cert
	id := connect.SpiffeIDSigningForCluster(c.clusterID)
	keyID, err := connect.KeyId(privKey.Public())
	if err != nil {
		return "", err
	}

	// Create the CA cert
	uid, err := connect.CompactUID()
	if err != nil {
		return "", err
	}
	cn := connect.CACN(structs.ConsulCAProvider, uid, c.clusterID, c.isPrimary)
	serialNum := &big.Int{}
	serialNum.SetUint64(sn)
	template := x509.Certificate{
		SerialNumber:          serialNum,
		Subject:               pkix.Name{CommonName: cn},
		URIs:                  []*url.URL{id.URI()},
		BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign |
			x509.KeyUsageDigitalSignature,
		IsCA:           true,
		NotAfter:       time.Now().Add(rootCertTTL),
		NotBefore:      time.Now(),
		AuthorityKeyId: keyID,
		SubjectKeyId:   keyID,
	}
	return createCertPEM(&template, &template, privKey.Public(), privKey)
}

func (c *ConsulProvider) parseTestState(rawConfig map[string]interface{}, state map[string]string) {
	c.testState = testStateFromConfig(rawConfig["test_state"])
	// If the config does not give test_state, but there is state from a
	// previous provider, use that state. Usually a provider with state keeps
	// the state that it gets.
	if len(state) > 0 && c.testState == nil {
		c.testState = state
	}
}

// testStateFromConfig returns the test_state value of the config, or nil.
func testStateFromConfig(raw interface{}) map[string]string {
	switch ts := raw.(type) {
	case map[string]string:
		return ts
	case map[string]interface{}:
		// The config of a secondary goes through the state store before the call to
		// Configure. The RPC calls with msgpack have the same effect. So a
		// map[string]string becomes a map[string]interface{}. We accept that case
		// only. There is no strict error check, because this is test-only code (a
		// config key without docs). A bad test_state config by mistake must not stop
		// the CA setup and make a live cluster unavailable.
		out := make(map[string]string, len(ts))
		for k, v := range ts {
			if str, ok := v.(string); ok {
				out[k] = str
			}
		}
		return out
	default:
		return nil
	}
}
