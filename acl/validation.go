// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"fmt"
	"regexp"
	"strings"
)

// The maximum lengths of the names.
const (
	// ServiceIdentityNameMaxLength is the maximum length of a service
	// identity name.
	ServiceIdentityNameMaxLength = 256
	// NodeIdentityNameMaxLength is the maximum length of a node identity
	// name.
	NodeIdentityNameMaxLength = 256
	// PolicyNameMaxLength is the maximum length of a policy name.
	PolicyNameMaxLength = 128
)

// The patterns of the names. The functions below compile them at each call,
// because they run only when a client writes an ACL object.
const (
	identityNamePattern   = `^[a-z0-9]([a-z0-9\-_]*[a-z0-9])?$`
	policyNamePattern     = `^[A-Za-z0-9\-_]+/?[A-Za-z0-9\-_]*$`
	roleNamePattern       = `^[A-Za-z0-9\-_]{1,256}$`
	authMethodNamePattern = `^[A-Za-z0-9\-_]{1,128}$`
)

// IsValidServiceIdentityName reports whether a service identity can have
// the name. The catalog accepts more names than this function.
func IsValidServiceIdentityName(name string) bool {
	if len(name) < 1 || len(name) > ServiceIdentityNameMaxLength {
		return false
	}
	return regexp.MustCompile(identityNamePattern).MatchString(name)
}

// IsValidNodeIdentityName reports whether a node identity can have the
// name. The catalog accepts more names than this function.
func IsValidNodeIdentityName(name string) bool {
	if len(name) < 1 || len(name) > NodeIdentityNameMaxLength {
		return false
	}
	return regexp.MustCompile(identityNamePattern).MatchString(name)
}

// ValidatePolicyName returns an error that gives the reason when a policy
// cannot have the name.
func ValidatePolicyName(name string) error {
	if len(name) < 1 || len(name) > PolicyNameMaxLength {
		return fmt.Errorf("invalid policy: invalid Name. Length must be greater than 0 and less than %d", PolicyNameMaxLength)
	}

	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, ReservedBuiltinPrefix) {
		return fmt.Errorf("invalid policy: invalid Name. Names cannot be prefixed with '/' or '%s'", ReservedBuiltinPrefix)
	}

	if !regexp.MustCompile(policyNamePattern).MatchString(name) {
		return fmt.Errorf("invalid policy: invalid Name. Only alphanumeric characters, a single '/', '-' and '_' are allowed")
	}
	return nil
}

// IsValidRoleName reports whether a role can have the name.
func IsValidRoleName(name string) bool {
	return regexp.MustCompile(roleNamePattern).MatchString(name)
}

// IsValidAuthMethodName reports whether an auth method can have the name.
func IsValidAuthMethodName(name string) bool {
	return regexp.MustCompile(authMethodNamePattern).MatchString(name)
}
