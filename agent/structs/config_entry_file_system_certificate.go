// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/infrashift/openmiso/acl"
)

// FileSystemCertificateConfigEntry gives the paths of a TLS certificate and its
// private key for an API gateway (ADR-0031). Envoy reads the files on the host of
// the gateway. The servers do not read them, so Raft does not hold the key.
type FileSystemCertificateConfigEntry struct {
	// Kind is FileSystemCertificate.
	Kind string

	// Name is the name that a listener of an API gateway uses.
	Name string

	// Certificate is the absolute path of the certificate chain in PEM format.
	Certificate string
	// PrivateKey is the absolute path of the private key in PEM format.
	PrivateKey string `alias:"private_key"`

	Meta               map[string]string `json:",omitempty"`
	acl.EnterpriseMeta `mapstructure:",squash"`
	RaftIndex
}

// GetKind implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) GetKind() string { return FileSystemCertificate }

// GetName implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) GetName() string { return e.Name }

// Normalize implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) Normalize() error { return nil }

// GetMeta implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) GetMeta() map[string]string { return e.Meta }

// GetEnterpriseMeta implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return &e.EnterpriseMeta
}

// GetRaftIndex implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) GetRaftIndex() *RaftIndex { return &e.RaftIndex }

func (e *FileSystemCertificateConfigEntry) Validate() error { //nolint:revive // STE does not permit the first word of the comment that revive wants.
	// This does not read the files, because they are on the host of the gateway.
	if err := validateConfigEntryMeta(e.Meta); err != nil {
		return err
	}
	if err := checkCertificatePath("Certificate", e.Certificate); err != nil {
		return err
	}
	return checkCertificatePath("PrivateKey", e.PrivateKey)
}

// checkCertificatePath accepts only an absolute path. A relative path depends on
// the directory in which Envoy starts. PEM text in the field is a usual error, and
// the error must not contain it.
func checkCertificatePath(field, path string) error {
	if path == "" {
		return fmt.Errorf("%s is required", field)
	}
	if strings.ContainsFunc(path, unicode.IsControl) || !filepath.IsAbs(path) {
		return fmt.Errorf("%s must be the absolute path of a file", field)
	}
	return nil
}

// CanRead implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) CanRead(authz acl.Authorizer) error {
	var authzContext acl.AuthorizerContext
	e.FillAuthzContext(&authzContext)
	return authz.ToAllowAuthorizer().MeshReadAllowed(&authzContext)
}

// CanWrite implements ConfigEntry.
func (e *FileSystemCertificateConfigEntry) CanWrite(authz acl.Authorizer) error {
	var authzContext acl.AuthorizerContext
	e.FillAuthzContext(&authzContext)
	return authz.ToAllowAuthorizer().MeshWriteAllowed(&authzContext)
}
