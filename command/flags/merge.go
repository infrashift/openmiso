// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package flags

import (
	"flag"

	"github.com/infrashift/openmiso/lib/assert"
)

// Merge adds each flag of src to dst. dst must not be nil. src can be nil.
func Merge(dst, src *flag.FlagSet) {
	assert.That(dst != nil, "flags.Merge: dst cannot be nil")
	if src == nil {
		return
	}
	src.VisitAll(func(f *flag.Flag) {
		dst.Var(f.Value, f.Name, f.Usage)
	})
}
