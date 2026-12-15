// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"
)

// MaxNamespaceNameLength is the maximum length of a namespace name. It is the
// maximum length of a DNS label.
const MaxNamespaceNameLength = 63

// ErrNamespaceNotFound is the error for a namespace that does not exist.
var ErrNamespaceNotFound = errors.New("namespace not found") // semscope: allow(NASA-P10-06) a sentinel error

// ErrNamespaceBeingDeleted is the error for a write into a namespace that
// has a delete request.
var ErrNamespaceBeingDeleted = errors.New("namespace is being deleted") // semscope: allow(NASA-P10-06) a sentinel error

// ErrInvalidNamespaceName is the error for a namespace name that does not
// obey the name rules of ADR-0024.
var ErrInvalidNamespaceName = errors.New("invalid namespace name") // semscope: allow(NASA-P10-06) a sentinel error

// ValidateNamespaceName gives an error when name is not a valid namespace
// name. A valid name has 1 to 63 lowercase letters, digits and hyphens. It
// starts and ends with a letter or a digit. Call NormalizeNamespace first
// to make the name lowercase.
func ValidateNamespaceName(name string) error {
	if name == "" || len(name) > MaxNamespaceNameLength {
		return fmt.Errorf("%w %q: use 1 to %d characters", ErrInvalidNamespaceName, name, MaxNamespaceNameLength)
	}
	last := len(name) - 1
	for i := range len(name) {
		c := name[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if alnum || (c == '-' && i != 0 && i != last) {
			continue
		}
		return fmt.Errorf("%w %q: use lowercase letters, digits and hyphens, and start and end with a letter or a digit", ErrInvalidNamespaceName, name)
	}
	return nil
}

// RequireDefaultOrWildcardNamespace gives the namespace of m its normal
// form. Then it gives ErrNamespaceNotFound when the namespace is not the
// default namespace or the wildcard. A read can use the wildcard. The state
// store refuses a write with the wildcard. TODO(ADR-0024): until step 4, the
// server uses it to refuse each other namespace, as 1.16.3 did.
func (m *EnterpriseMeta) RequireDefaultOrWildcardNamespace() error {
	if m == nil {
		return nil
	}
	m.NormalizeNamespace()
	if m.Namespace == "" || m.Namespace == WildcardName {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrNamespaceNotFound, m.Namespace)
}
