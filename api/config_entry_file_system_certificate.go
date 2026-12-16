// SPDX-License-Identifier: MPL-2.0

package api

// FileSystemCertificateConfigEntry is the config entry of a TLS certificate and
// its private key in files on the host of an API gateway.
type FileSystemCertificateConfigEntry struct {
	// Kind is the kind of the config entry. Set it to
	// api.FileSystemCertificate.
	Kind string

	// Name is the name that a listener of an API gateway uses.
	Name string

	// Certificate is the absolute path of the certificate chain in PEM format.
	Certificate string
	// PrivateKey is the absolute path of the private key in PEM format.
	PrivateKey string `alias:"private_key"`

	// Meta is the metadata of the config entry.
	Meta map[string]string `json:",omitempty"`

	// CreateIndex is the Raft index at which the server made this entry. Only
	// the server sets this field.
	CreateIndex uint64

	// ModifyIndex is the index for the check-and-set operations.
	ModifyIndex uint64

	// Partition is the partition of the config entry.
	Partition string `json:",omitempty"`

	// Namespace is the namespace of the config entry.
	Namespace string `json:",omitempty"`
}

// GetKind implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetKind() string { return FileSystemCertificate }

// GetName implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetName() string { return a.Name }

// GetPartition implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetPartition() string { return a.Partition }

// GetNamespace implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetNamespace() string { return a.Namespace }

// GetMeta implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetMeta() map[string]string { return a.Meta }

// GetCreateIndex implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetCreateIndex() uint64 { return a.CreateIndex }

// GetModifyIndex implements ConfigEntry.
func (a *FileSystemCertificateConfigEntry) GetModifyIndex() uint64 { return a.ModifyIndex }
