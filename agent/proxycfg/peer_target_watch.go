// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import "github.com/infrashift/openmiso/lib/assert"

// stopPeerTargetWatch stops the peer endpoint watch and the trust bundle
// watch of a peered discovery chain target, but only when no other upstream
// uses them. Two upstreams can have the same peered target, and all upstreams
// to one peer use the same trust bundle. Before, the end of one upstream
// stopped the watches for all of them.
//
// The caller must first remove the target from WatchedUpstreams.
func (u *ConfigSnapshotUpstreams) stopPeerTargetWatch(targetID string) {
	assert.That(targetID != "", "a chain target has an ID")
	targetUID := NewUpstreamIDFromTargetID(targetID)
	assert.That(targetUID.Name != "", "a chain target names a service")
	if targetUID.Peer == "" {
		return
	}

	targetUsed, peerUsed := u.peerTargetInUse(&targetUID)
	if !targetUsed {
		u.PeerUpstreamEndpoints.CancelWatch(targetUID)
	}
	if !peerUsed {
		u.UpstreamPeerTrustBundles.CancelWatch(targetUID.Peer)
	}
}

// peerTargetInUse tells if a chain target or an upstream still uses the peer
// endpoints of targetUID. It also tells if one uses the trust bundle of the peer.
func (u *ConfigSnapshotUpstreams) peerTargetInUse(targetUID *UpstreamID) (targetUsed, peerUsed bool) {
	assert.That(targetUID.Peer != "", "the caller gives only a peer target")
	use := func(uid UpstreamID) {
		if uid.Peer != targetUID.Peer {
			return
		}
		peerUsed = true
		if uid == *targetUID {
			targetUsed = true
		}
	}
	for _, targets := range u.WatchedUpstreams {
		for id := range targets {
			use(NewUpstreamIDFromTargetID(id))
		}
	}
	for uid := range u.UpstreamConfig {
		use(uid)
	}
	for uid := range u.PeeredUpstreams {
		use(uid)
	}
	assert.That(peerUsed || !targetUsed, "a target in use also uses its peer")
	return targetUsed, peerUsed
}
