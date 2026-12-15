// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pbservice

import (
	fuzz "github.com/google/gofuzz"

	"github.com/infrashift/openmiso/acl"
)

// randEnterpriseMeta sets a partition and a namespace in the normal form.
func randEnterpriseMeta(m *acl.EnterpriseMeta, c fuzz.Continue) {
	names := []string{"", "a", "team-b"}
	m.Partition, m.Namespace = names[c.Intn(len(names))], names[c.Intn(len(names))]
}
