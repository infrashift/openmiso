// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	testing "github.com/infrashift/openmiso/lib/testinf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

//nolint:unparam // CE has no extra variations, so the results are always nil.
func extraDiscoChainConfig(t testing.T, variation string, _ acl.EnterpriseMeta) ([]structs.ConfigEntry, []*pbpeering.Peering) {
	t.Fatalf("unexpected variation: %q", variation)
	return nil, nil
}

//nolint:unparam // CE has no extra variations, so the results are always nil.
func extraUpdateEvents(t testing.T, variation string, _ *UpstreamID) []UpdateEvent {
	t.Fatalf("unexpected variation: %q", variation)
	return nil
}
