// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// TestStopPeerTargetWatch checks that the end of one upstream does not stop
// the peer watches that another upstream still uses.
func TestStopPeerTargetWatch(t *testing.T) {
	t.Parallel()

	target := func(service string) string {
		return structs.NewDiscoveryTarget(structs.DiscoveryTargetOpts{Service: service, Peer: "cluster-01"}).ID
	}
	newSnap := func(targets map[string][]string) *ConfigSnapshotUpstreams {
		u := &ConfigSnapshotUpstreams{
			WatchedUpstreams:         make(map[UpstreamID]map[string]context.CancelFunc),
			PeerUpstreamEndpoints:    watch.NewMap[UpstreamID, structs.CheckServiceNodes](),
			UpstreamPeerTrustBundles: watch.NewMap[PeerName, *pbpeering.PeeringTrustBundle](),
		}
		for upstream, ids := range targets {
			uid := UpstreamID{Name: upstream}
			u.WatchedUpstreams[uid] = make(map[string]context.CancelFunc)
			for _, id := range ids {
				u.WatchedUpstreams[uid][id] = func() {}
				targetUID := NewUpstreamIDFromTargetID(id)
				if !u.PeerUpstreamEndpoints.IsWatched(targetUID) {
					u.PeerUpstreamEndpoints.InitWatch(targetUID, func() {})
				}
				if !u.UpstreamPeerTrustBundles.IsWatched(targetUID.Peer) {
					u.UpstreamPeerTrustBundles.InitWatch(targetUID.Peer, func() {})
				}
			}
		}
		return u
	}
	stop := func(u *ConfigSnapshotUpstreams, upstream, id string) {
		delete(u.WatchedUpstreams[UpstreamID{Name: upstream}], id)
		u.stopPeerTargetWatch(id)
	}

	t.Run("two upstreams with the same target", func(t *testing.T) {
		db := target("db")
		u := newSnap(map[string][]string{"a": {db}, "b": {db}})
		dbUID := NewUpstreamIDFromTargetID(db)

		stop(u, "a", db)
		require.True(t, u.PeerUpstreamEndpoints.IsWatched(dbUID))
		require.True(t, u.UpstreamPeerTrustBundles.IsWatched("cluster-01"))

		stop(u, "b", db)
		require.False(t, u.PeerUpstreamEndpoints.IsWatched(dbUID))
		require.False(t, u.UpstreamPeerTrustBundles.IsWatched("cluster-01"))
	})

	t.Run("two targets of the same peer", func(t *testing.T) {
		db, api := target("db"), target("api")
		u := newSnap(map[string][]string{"a": {db}, "b": {api}})

		stop(u, "a", db)
		require.False(t, u.PeerUpstreamEndpoints.IsWatched(NewUpstreamIDFromTargetID(db)))
		require.True(t, u.PeerUpstreamEndpoints.IsWatched(NewUpstreamIDFromTargetID(api)))
		require.True(t, u.UpstreamPeerTrustBundles.IsWatched("cluster-01"))
	})
}
