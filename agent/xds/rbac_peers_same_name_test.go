// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// TestMakeRBACRules_SameNameFromTwoPeers checks the RBAC rules for two
// sources with the same name in two peers. Each source must have its own
// principal with the trust domain of its peer.
func TestMakeRBACRules_SameNameFromTwoPeers(t *testing.T) {
	t.Parallel()

	newIxn := func(peer string) *structs.Intention {
		ixn := &structs.Intention{
			SourceName:      "web",
			SourcePeer:      peer,
			DestinationName: "db",
			Action:          structs.IntentionActionAllow,
		}
		ixn.FillPartitionAndNamespace(nil, true)
		return ixn
	}
	bundles := []*pbpeering.PeeringTrustBundle{
		{PeerName: "peer-a", TrustDomain: "a.domain", ExportedPartition: "default"},
		{PeerName: "peer-b", TrustDomain: "b.domain", ExportedPartition: "default"},
	}
	local := rbacLocalInfo{trustDomain: "test.consul", datacenter: "dc1", partition: "default"}

	for _, isHTTP := range []bool{false, true} {
		rules, err := makeRBACRules(
			structs.SimplifiedIntentions{newIxn("peer-a"), newIxn("peer-b")},
			false, local, isHTTP, bundles, nil,
		)
		require.NoError(t, err)
		out, err := protojson.Marshal(rules)
		require.NoError(t, err)
		// The JSON escapes the backslash of the escaped dot.
		require.Contains(t, string(out), `spiffe://a\\.domain/ns/default/dc/[^/]+/svc/web`)
		require.Contains(t, string(out), `spiffe://b\\.domain/ns/default/dc/[^/]+/svc/web`)
	}
}
