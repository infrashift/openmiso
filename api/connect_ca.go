// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"fmt"
	"time"

	"github.com/go-viper/mapstructure/v2"
)

// CAConfig is the structure for the Connect CA configuration.
type CAConfig struct {
	// Provider is the name of the CA provider that the cluster uses.
	Provider string

	// Config is the configuration of the provider. It can have any keys.
	// Put only primitive values and containers (for example lists and maps)
	// in it.
	Config map[string]interface{}

	// State is data that the provider can keep for use after a restart or a
	// change of the leader. You can only read it. For example, it can contain
	// the UUIDs of resources that the provider made. It is an error to set
	// State when you write a configuration.
	State map[string]string

	// ForceWithoutCrossSigning tells the server to change the CA configuration
	// also when the current CA cannot cross-sign certificates. During the
	// rollout, a proxy that does not have the new root certificate yet rejects
	// the new leaf certificates. Some connections can fail for a short time.
	// But it is the only option to change or replace a CA that cannot
	// cross-sign.
	ForceWithoutCrossSigning bool

	CreateIndex uint64
	ModifyIndex uint64
}

// CommonCAProviderConfig is the common options available to all CA providers.
type CommonCAProviderConfig struct {
	LeafCertTTL      time.Duration
	RootCertTTL      time.Duration
	SkipValidate     bool
	CSRMaxPerSecond  float32
	CSRMaxConcurrent int
}

// ConsulCAProviderConfig is the config for the built-in Consul CA provider.
type ConsulCAProviderConfig struct {
	CommonCAProviderConfig `mapstructure:",squash"`

	PrivateKey          string
	RootCert            string
	IntermediateCertTTL time.Duration
}

// ParseConsulCAConfig takes a raw config map and returns a parsed
// ConsulCAProviderConfig.
func ParseConsulCAConfig(raw map[string]interface{}) (*ConsulCAProviderConfig, error) {
	var config ConsulCAProviderConfig
	decodeConf := &mapstructure.DecoderConfig{
		DecodeHook:       mapstructure.StringToTimeDurationHookFunc(),
		Result:           &config,
		WeaklyTypedInput: true,
	}

	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return nil, err
	}

	if err := decoder.Decode(raw); err != nil {
		return nil, fmt.Errorf("error decoding config: %w", err)
	}

	return &config, nil
}

// CARootList is the structure for the results of listing roots.
type CARootList struct {
	ActiveRootID string
	TrustDomain  string
	Roots        []*CARoot
}

// CARoot is a root CA certificate that the cluster trusts.
type CARoot struct {
	// ID is the globally unique ID (UUID) of this CA root.
	ID string

	// Name is a human-friendly name for this CA root. This value is
	// opaque to Consul and is not used for anything internally.
	Name string

	// RootCertPEM is the PEM-encoded public certificate.
	RootCertPEM string `json:"RootCert"`

	// Active is true if this is the current active CA. Only one CA can be
	// active. For each method that changes roots in the state store, write
	// tests that make sure that two or more roots cannot be active.
	Active bool

	CreateIndex uint64
	ModifyIndex uint64
}

// LeafCert is a certificate that a Connect CA issued.
type LeafCert struct {
	// SerialNumber is the unique serial number for this certificate. Its
	// format is standard hex with a `:` between the bytes.
	SerialNumber string

	// CertPEM and PrivateKeyPEM are the PEM-encoded certificate and private
	// key for that certificate. Do not keep them in the state store. The
	// response of the sign API contains them.
	CertPEM       string `json:",omitempty"`
	PrivateKeyPEM string `json:",omitempty"`

	// Service is the name of the service that the CA issued the certificate
	// for. ServiceURI is the URI value of the certificate.
	Service    string
	ServiceURI string

	// ValidAfter and ValidBefore are the validity periods for the
	// certificate.
	ValidAfter  time.Time
	ValidBefore time.Time

	CreateIndex uint64
	ModifyIndex uint64
}

// CARoots returns the list of the CA roots that are available.
func (h *Connect) CARoots(q *QueryOptions) (*CARootList, *QueryMeta, error) {
	return queryPointer[CARootList](q.Context(), h.c, "/v1/connect/ca/roots", nil, q)
}

// CAGetConfig returns the current CA configuration.
func (h *Connect) CAGetConfig(q *QueryOptions) (*CAConfig, *QueryMeta, error) {
	return queryPointer[CAConfig](q.Context(), h.c, "/v1/connect/ca/configuration", nil, q)
}

// CASetConfig sets the current CA configuration.
func (h *Connect) CASetConfig(conf *CAConfig, q *WriteOptions) (*WriteMeta, error) {
	return h.c.write("/v1/connect/ca/configuration", conf, nil, q)
}
