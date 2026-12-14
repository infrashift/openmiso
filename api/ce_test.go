// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

// These defaults are `"default"` in the enterprise version and `""` in CE.
// Use these constants when an operation needs a default value. In CE, the
// operation refuses a value that is not empty.
const (
	defaultNamespace = ""
	defaultPartition = ""
)
