// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dns

import (
	"errors"
)

// IsValidLabel tells if name is a valid DNS label (RFC 1123). A valid label
// has 1 to 63 ASCII letters, digits and dashes, and starts and ends with a
// letter or a digit.
// Note: RFC 1123 differs from RFC 1035 only in one rule: a label of RFC 1123
// can start with a digit.
func IsValidLabel(name string) bool {
	n := len(name)
	if n == 0 || n > MaxLabelLength {
		return false
	}
	if !isAlphaNum(name[0]) || !isAlphaNum(name[n-1]) {
		return false
	}
	return !HasInvalidNameChar(name)
}

// ValidateLabel is the same as IsValidLabel, but it returns an error and not
// false when name is not a valid DNS label. The error tells the rules of a
// valid DNS label.
func ValidateLabel(name string) error {
	if !IsValidLabel(name) {
		return errors.New("a valid DNS label must consist of lower case alphanumeric characters or '-', and must start and end with an alphanumeric character")
	}
	return nil
}
