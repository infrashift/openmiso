// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package dns holds the DNS name rules and the recursor strategies of the
// agent.
package dns

import (
	"math/rand"
)

// MaxLabelLength is the maximum length of a name in a DNS label.
const MaxLabelLength = 63

// HasInvalidNameChar tells if name has a character that a DNS name cannot
// contain. A DNS name can contain only ASCII letters, digits and dashes.
func HasInvalidNameChar(name string) bool {
	for i := 0; i < len(name); i++ {
		if !isLabelChar(name[i]) {
			return true
		}
	}
	return false
}

// isLabelChar tells if c is an ASCII letter, a digit or a dash.
func isLabelChar(c byte) bool {
	return isAlphaNum(c) || c == '-'
}

// isAlphaNum tells if c is an ASCII letter or a digit.
func isAlphaNum(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// RecursorStrategy is the order in which the agent queries its recursors.
type RecursorStrategy string

const (
	// RecursorStrategySequential queries the recursors in the order of the
	// configuration.
	RecursorStrategySequential RecursorStrategy = "sequential"
	// RecursorStrategyRandom queries the recursors in a random order.
	RecursorStrategyRandom RecursorStrategy = "random"
)

// Indexes returns the indexes 0 to n-1 of the recursors in the order of the
// strategy.
func (s RecursorStrategy) Indexes(n int) []int {
	switch s {
	case RecursorStrategyRandom:
		return rand.Perm(n) //nolint:gosec // G404: the order spreads the load. It is not a secret.
	default:
		idxs := make([]int, n)
		for i := range idxs {
			idxs[i] = i
		}
		return idxs
	}
}
