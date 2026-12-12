// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package testinf gives the type T to the test helpers in non-test files. T
// is the standard `testing.TB`. The package replaces the archived module
// `github.com/mitchellh/go-testing-interface`. The helpers import it with the
// name of that module, so they keep the type name `testing.T`.
package testinf

import stdtesting "testing"

// T is the interface of `*testing.T` and `*testing.B`.
type T = stdtesting.TB
