// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	testing "github.com/infrashift/openmiso/lib/testinf"
)

// TestIntention returns a valid, uninserted (no ID set) intention.
func TestIntention(t testing.T) *Intention {
	ixn := &Intention{
		SourceNS:        IntentionDefaultNamespace,
		SourceName:      "api",
		DestinationNS:   IntentionDefaultNamespace,
		DestinationName: "db",
		Action:          IntentionActionAllow,
		SourceType:      IntentionSourceConsul,
		Meta:            map[string]string{},
	}
	ixn.FillPartitionAndNamespace(nil, true)
	return ixn
}
