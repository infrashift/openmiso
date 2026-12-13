// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"
	"strings"
)

// The text of the ACL errors. An RPC error loses its type, so the IsErr*
// functions compare the text. Keep the text the same on each server.
const (
	errNotFound         = "ACL not found"
	errRootDenied       = "cannot resolve root ACL"
	errDisabled         = "ACL support disabled"
	errPermissionDenied = "Permission denied"
)

var (
	// ErrNotFound tells that no ACL object has the given ID.
	ErrNotFound = errors.New(errNotFound) // semscope: allow(NASA-P10-06) a sentinel error

	// ErrRootDenied tells that a token tries to use a root policy name.
	ErrRootDenied = errors.New(errRootDenied) // semscope: allow(NASA-P10-06) a sentinel error

	// ErrDisabled tells that the ACL system is off.
	ErrDisabled = errors.New(errDisabled) // semscope: allow(NASA-P10-06) a sentinel error

	// ErrPermissionDenied tells that an ACL rule denies the operation.
	ErrPermissionDenied = PermissionDeniedError{} // semscope: allow(NASA-P10-06) a sentinel error
)

// IsErrNotFound checks if the given error message is comparable to
// ErrNotFound.
func IsErrNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), errNotFound)
}

// IsErrRootDenied checks if the given error message is comparable to
// ErrRootDenied.
func IsErrRootDenied(err error) bool {
	return err != nil && strings.Contains(err.Error(), errRootDenied)
}

// IsErrDisabled checks if the given error message is comparable to
// ErrDisabled.
func IsErrDisabled(err error) bool {
	return err != nil && strings.Contains(err.Error(), errDisabled)
}

// IsErrPermissionDenied checks if the given error message is comparable
// to ErrPermissionDenied.
func IsErrPermissionDenied(err error) bool {
	return err != nil && strings.Contains(err.Error(), errPermissionDenied)
}

// PermissionDeniedError tells that an ACL rule denies an operation. An
// error has a Cause, or it has the other fields. It does not have both.
type PermissionDeniedError struct {
	// Cause tells the reason, for example a token that is not valid.
	Cause string

	// Accessor is the AccessorID of the token.
	Accessor string
	// Resource is the type of the resource, for example service.
	Resource Resource
	// AccessLevel is the access that the operation needs, for example read.
	AccessLevel AccessLevel
	// ResourceID is the name of the resource, for example "sidecar-proxy-1".
	ResourceID ResourceDescriptor
}

// Error gives the text of the error. There are four types of errors:
//  1. A named resource without a context.
//  2. A resource without a name, with a context.
//  3. A global permission without a context.
//  4. An error with only a cause, for example a token that is not valid.
func (e PermissionDeniedError) Error() string {
	var message strings.Builder
	message.WriteString(errPermissionDenied)

	// Type 4)
	if e.Cause != "" {
		fmt.Fprintf(&message, ": %s", e.Cause)
		return message.String()
	}
	// Only ErrPermissionDenied has no resource.
	if e.Resource == "" {
		return message.String()
	}

	if e.Accessor == AnonymousTokenID {
		message.WriteString(": anonymous token")
	} else {
		fmt.Fprintf(&message, ": token with AccessorID '%s'", e.Accessor)
	}

	fmt.Fprintf(&message, " lacks permission '%s:%s'", e.Resource, e.AccessLevel.String())

	if e.ResourceID.Name != "" {
		fmt.Fprintf(&message, " on %s", e.ResourceID.ToString())
	}

	if e.Accessor == AnonymousTokenID {
		message.WriteString(". The anonymous token is used implicitly when a request does not specify a token.")
	}
	return message.String()
}

// PermissionDenied gives a PermissionDeniedError with only a cause. The cause
// is the result of fmt.Sprintf with msg and args.
func PermissionDenied(msg string, args ...interface{}) PermissionDeniedError {
	cause := fmt.Sprintf(msg, args...)
	return PermissionDeniedError{Cause: cause}
}

// PermissionDeniedByACL gives a PermissionDeniedError for a named resource.
func PermissionDeniedByACL(authz Authorizer, context *AuthorizerContext, resource Resource, accessLevel AccessLevel, resourceID string) PermissionDeniedError {
	desc := NewResourceDescriptor(resourceID, context)
	return PermissionDeniedError{Accessor: extractAccessorID(authz), Resource: resource, AccessLevel: accessLevel, ResourceID: desc}
}

// PermissionDeniedByACLUnnamed gives a PermissionDeniedError for a resource
// without a name.
func PermissionDeniedByACLUnnamed(authz Authorizer, context *AuthorizerContext, resource Resource, accessLevel AccessLevel) PermissionDeniedError {
	desc := NewResourceDescriptor("", context)
	return PermissionDeniedError{Accessor: extractAccessorID(authz), Resource: resource, AccessLevel: accessLevel, ResourceID: desc}
}

func extractAccessorID(authz interface{}) string {
	var accessor string
	switch v := authz.(type) {
	case AllowAuthorizer:
		accessor = v.AccessorID
	case string:
		accessor = v
	}
	return accessor
}

// ResourceNotExistError gives an error that wraps ErrNotFound for an ACL
// object of the given type.
func ResourceNotExistError(resourceType string, entMeta EnterpriseMeta) error {
	if ns := entMeta.NamespaceOrEmpty(); ns != "" {
		return fmt.Errorf("requested %s not found in namespace %s: %w", resourceType, ns, ErrNotFound)
	}
	return fmt.Errorf("requested %s does not exist: %w", resourceType, ErrNotFound)
}
