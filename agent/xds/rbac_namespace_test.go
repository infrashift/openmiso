// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestMakeRBACNetworkFilter_SourceNamespace checks that the RBAC principal
// of an intention has the namespace of the source (ADR-0024). Before batch
// 7b-1, an intention from team-a/web allowed default/web.
func TestMakeRBACNetworkFilter_SourceNamespace(t *testing.T) {
	t.Parallel()
	localInfo := rbacLocalInfo{trustDomain: "1234.miso", datacenter: "dc1"}
	ixn := &structs.Intention{
		SourceNS: "team-a", SourceName: "web",
		DestinationNS: "default", DestinationName: "api",
		Action: structs.IntentionActionAllow, Precedence: 9,
	}
	filter, err := makeRBACNetworkFilter(structs.SimplifiedIntentions{ixn}, false, localInfo, nil)
	require.NoError(t, err)
	out := protoToJSON(t, filter)
	require.Contains(t, out, `/ns/team-a/dc/[^/]+/svc/web$`)
	require.NotContains(t, out, `/ns/default/dc/[^/]+/svc/web$`)

	wildcard := &structs.Intention{
		SourceNS: "team-a", SourceName: "*",
		DestinationNS: "default", DestinationName: "api",
		Action: structs.IntentionActionAllow, Precedence: 8,
	}
	filter, err = makeRBACNetworkFilter(structs.SimplifiedIntentions{wildcard}, false, localInfo, nil)
	require.NoError(t, err)
	require.Contains(t, protoToJSON(t, filter), `/ns/team-a/dc/[^/]+/svc/[^/]+$`)
}
