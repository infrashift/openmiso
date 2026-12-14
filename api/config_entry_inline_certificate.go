// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// InlineCertificateConfigEntry is the config entry of a TLS certificate and
// its private key. The entry holds the PEM data inline.
type InlineCertificateConfigEntry struct {
	// Kind is the kind of the config entry. Set it to api.InlineCertificate.
	Kind string

	// Name connects the config entry to its tcp-route service. Make it the
	// same as the name in the service definition.
	Name string

	// Certificate is the public certificate component of an x509 key pair encoded in raw PEM format.
	Certificate string
	// PrivateKey is the private key component of an x509 key pair encoded in raw PEM format.
	PrivateKey string `alias:"private_key"`

	// Meta is the metadata of the config entry.
	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. Only
	// the server sets this field.
	CreateIndex uint64

	// ModifyIndex is the index for the check-and-set operations. You can also
	// put it in the WaitIndex of the QueryOptions to make a query that waits
	// for a change.
	ModifyIndex uint64

	// Partition is the partition of the config entry. Only Consul Enterprise
	// has partitions.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the config entry. Only Consul Enterprise
	// has namespaces.
	Namespace string `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetKind() string { return InlineCertificate }

// GetName implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetName() string { return a.Name }

// GetPartition implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetPartition() string { return a.Partition }

// GetNamespace implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetNamespace() string { return a.Namespace }

// GetMeta implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetMeta() map[string]string { return a.Meta }

// GetCreateIndex implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetCreateIndex() uint64 { return a.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (a *InlineCertificateConfigEntry) GetModifyIndex() uint64 { return a.ModifyIndex }
