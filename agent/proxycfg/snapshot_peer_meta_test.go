// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestUpstreamPeerMeta_NoPeerMeta verifies that an instance from a peer with
// no peering service meta gives no meta. The data comes from a peer cluster,
// which can send such an instance. Before, the xDS build panicked.
func TestUpstreamPeerMeta_NoPeerMeta(t *testing.T) {
	uid := UpstreamID{Name: "api", Peer: "peer1"}
	u := &ConfigSnapshotUpstreams{
		PeerUpstreamEndpoints: watch.NewMap[UpstreamID, structs.CheckServiceNodes](),
	}
	u.PeerUpstreamEndpoints.InitWatch(uid, nil)

	require.True(t, u.PeerUpstreamEndpoints.Set(uid, structs.CheckServiceNodes{{
		Node:    &structs.Node{Node: "n1"},
		Service: &structs.NodeService{Service: "api"},
	}}))
	var ok bool
	require.NotPanics(t, func() { _, ok = u.UpstreamPeerMeta(&uid) })
	require.False(t, ok)

	meta := &structs.PeeringServiceMeta{SNI: []string{"api.default.peer1.external"}}
	require.True(t, u.PeerUpstreamEndpoints.Set(uid, structs.CheckServiceNodes{{
		Node: &structs.Node{Node: "n1"},
		Service: &structs.NodeService{
			Service: "api",
			Connect: structs.ServiceConnect{PeerMeta: meta},
		},
	}}))
	got, ok := u.UpstreamPeerMeta(&uid)
	require.True(t, ok)
	require.Equal(t, *meta, got)
}
