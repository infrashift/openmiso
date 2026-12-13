// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package ca

import (
	"crypto/x509"
	"errors"
)

//go:generate mockery --name Provider --inpackage

// ErrRateLimited is a sentinel error value. A provider can return it from each
// method when a temporary rate limit stops the operation. When the clients sign
// new certificates, they obey this and back off. This keeps the rotation fast
// and decreases the load on the servers and on the CA provider.
//
// semscope: allow(NASA-P10-06) callers compare errors with this sentinel value
var ErrRateLimited = errors.New("operation rate limited by CA provider")

// PrimaryUsesIntermediate is an optional interface of a CA provider. A provider
// implements it when it uses an intermediate cert in the primary datacenter and
// in the secondary. The leader uses it to find if the primary must renew the
// intermediate.
type PrimaryUsesIntermediate interface {
	// GenerateLeafSigningCert returns a new intermediate signing cert and makes it
	// the active intermediate. If the chain from the signing certificate to the
	// active root needs more than one intermediate, put them all in the bundle
	// here.
	GenerateLeafSigningCert() (string, error)
}

// ProviderConfig holds all the data that the server gives to `Configure` of a
// new provider instance. The provider must not change it. It must copy a map or
// a slice before it changes it.
type ProviderConfig struct {
	// ClusterID is the current Consul cluster ID.
	ClusterID string

	// Datacenter is the current Consul datacenter.
	Datacenter string

	// IsPrimary is true when the CA instance is in the primary DC. Usually it is
	// then a root, and the secondaries are intermediate CAs. But sometimes the
	// primary DC is an intermediate that an external CA signs, with the public cert
	// of that CA. So the old name `IsRoot` was not correct.
	IsPrimary bool

	// RawConfig is the user configuration of the provider. Each provider
	// has its own format and reads it as necessary.
	RawConfig map[string]interface{}

	// AuthFileDirs lists the directories that a Vault auth method can read
	// files from. The list comes from connect.ca_auth_file_dirs in the agent
	// configuration file, not from the CA configuration.
	AuthFileDirs []string

	// State is the State that the same provider wrote last. The server gives it
	// after a restart, after a configuration change, or after a leader election on
	// a new server, so that the operation continues. Do NOT store secrets in it.
	// The operators can read it in the API. Use it for small bits of state, for
	// example the UUIDs of external resources that the provider made and must
	// continue to manage.
	State map[string]string
}

// Provider is the interface between the server and an
// external CA. The CA signs the leaf certificates of the
// given SpiffeIDServices.
type Provider interface {
	// Configure sets up the provider from the given cluster ID, root status and
	// configuration values. rawConfig is the Config of the user. State is the
	// State that the same provider wrote last, before a restart or a configuration
	// change. The provider must not change the `rawConfig` or `state` maps,
	// because other goroutines can read them.
	Configure(cfg ProviderConfig) error

	// State returns the current provider state. If the provider stores only the
	// user configuration, it can return nil. The server calls it after each config
	// change, before it stores the new active config in the state store. The
	// server gives the last value to the next `Configure` calls, if the new
	// provider instance has the same type. So a provider can keep data, for
	// example the UUIDs of the resources that it manages. Each user with
	// operator:read can read this state in the API. So do not store secrets in it,
	// for example root private keys. Use only strings. The state goes through
	// msgpack, which often changes interface values.
	//
	// Note: other goroutines read the returned map, for example the Connect CA
	// Config RPC endpoint gives it to Configure. So do not return a pointer to a
	// map that the provider can change. If the Provider writes to the map only in
	// Configure, it can return the map. If not, return a copy of the state, so
	// that it does not change after the return.
	State() (map[string]string, error)

	// ActiveLeafSigningCert returns the current signing cert that this provider
	// uses for SPIFFE leaf certs. Note: it changes only when the server asks for
	// the change with GenerateLeafSigningCert. If not, the server can use the
	// wrong validation paths.
	ActiveLeafSigningCert() (string, error)

	// Sign signs a leaf certificate for the Connect proxies from a CSR. The
	// returned PEM must have only the leaf certificate. The server adds all the
	// intermediates that are necessary to verify it, from the active
	// intermediate and the cross-signed intermediates that it manages. Note: a
	// provider must return ErrRateLimited when an upstream rate limit stops the
	// operation, so that the clients can back off.
	Sign(*x509.CertificateRequest) (string, error)

	// Cleanup removes the resources of the provider when it stops permanently, for
	// example a temporary PKI backend in Vault for an intermediate CA. The server
	// gives the provider type change and the raw configuration of the other
	// provider, so that the provider can select the cleanup steps. For example, if
	// the Vault provider type does not change, the Vault provider checks if the
	// intermediate PKI path changes. If it does not change, the provider keeps
	// that path in Vault.
	Cleanup(providerTypeChange bool, otherConfig map[string]interface{}) error

	// TODO: when CAManager has separate types for primary/secondary invert this
	// relationship so that PrimaryProvider/SecondaryProvider embed Provider

	PrimaryProvider
	SecondaryProvider
}

// PrimaryProvider is a CA provider in the primary datacenter.
type PrimaryProvider interface {
	// The server calls GenerateCAChain:
	//   * to start the CA system when a server becomes the raft leader
	//   * when a change of the CA configuration can need a new root certificate.
	//
	// In the two cases, the server calls GenerateCAChain on a new provider
	// after Provider.Configure, and before all other calls to the
	// provider.
	//
	// From the provider and its configuration, GenerateCAChain returns
	// a single root certificate or a chain of certs.
	// The first certificate must be the primary CA that signs the intermediates of
	// the secondary datacenters. The last certificate must be the trusted CA.
	// The provider returns the CA chain that exists. If no chain exists, it makes
	// a new one and returns it.
	GenerateCAChain() (string, error)

	// SignIntermediate validates the CSR. The trust domain in the URI SAN must
	// match the local one, and the basic constraints of a CA certificate must be
	// correct. It returns a signed CA certificate with a path length constraint
	// of 0, so that the certificate cannot sign more CA certs. Note: a provider
	// must return ErrRateLimited when an upstream rate limit stops the operation,
	// so that the clients can back off.
	SignIntermediate(*x509.CertificateRequest) (string, error)

	// CrossSignCA accepts a CA certificate from another CA provider. It cross
	// signs it without changes, so that it makes a chain to the current root of
	// the CAProvider. It must keep the Distinguished Name, the Subject Alternative
	// Name, the SubjectKeyID and the other related extensions.
	// The new certificate must have a different Serial Number, and its
	// AuthorityKeyID is the current signing key of the CAProvider. The Issuer
	// fields change as necessary. CrossSignCA returns the new certificate as a
	// PEM string.
	//
	// If the CA provider does not support this operation, it can return an error,
	// but only if `SupportsCrossSigning` also returns false. Note: a provider
	// must return ErrRateLimited when an upstream rate limit stops the operation,
	// so that the clients can back off.
	CrossSignCA(*x509.Certificate) (string, error)

	// SupportsCrossSigning tells if the CA provider can cross-sign an external
	// root, so that a rotation does not stop the traffic. If the CA cannot do this, the user
	// must force an upgrade when that CA provider is the current CA. Then the
	// upgrade can interrupt the connections during the rollout.
	SupportsCrossSigning() (bool, error)
}

// SecondaryProvider is a CA provider in a secondary datacenter.
type SecondaryProvider interface {
	// GenerateIntermediateCSR returns a CSR for an intermediate CA
	// certificate. The primary CA signs the intermediate CA. The provider uses
	// it to sign the leaf certificates in the local datacenter.
	//
	// After the primary signs the certificate, the server calls
	// SecondaryProvider.SetIntermediate to store the intermediate CA.
	//
	// The second return value is an opaque string. The server gives it back to
	// the next call to SetIntermediate.
	GenerateIntermediateCSR() (string, string, error)

	// The server calls SetIntermediate to store a new leaf signing certificate and
	// the chain of certificates to the root CA certificate.
	//
	// The provider saves the certificates and uses them to sign the
	// leaf certificates in Provider.Sign.
	SetIntermediate(intermediatePEM, rootPEM, opaque string) error
}

// ChainResult is the result returned by PrimaryProvider.GenerateCAChain.
type ChainResult struct {
	// PEM encoded bundle of CA certificates. The first certificate must be the
	// primary CA that signs the intermediates of the secondary datacenters. The
	// last certificate must be the trusted CA.
	//
	// If the bundle has only one certificate, it is the primary CA and also the
	// trusted CA.
	PEM string

	// IntermediatePEM is an encoded bundle of CA certificates. Only the
	// providers that sign leaf certificates with an intermediate CA (e.g.
	// Vault) use it. Its issuer must make a chain to the trusted CA in PEM.
	IntermediatePEM string
}

// NeedsStop is an optional interface. With it, a CA gives a function that
// the server calls when it stops to use the CA instance. This is not the same
// as Cleanup(), because only the local provider instance stops, for example
// after a leader change.
type NeedsStop interface {
	Stop()
}
