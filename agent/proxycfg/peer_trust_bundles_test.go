// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// TestPeerTrustBundles_EmptyListRemovesBundles verifies that an empty list of
// peer trust bundles removes the old bundles. Before, the handlers kept them,
// and the proxy trusted the CA of a deleted peer until its state restarted.
func TestPeerTrustBundles_EmptyListRemovesBundles(t *testing.T) {
	ctx := context.Background()
	empty := &pbpeering.TrustBundleListByServiceResponse{}

	t.Run("connect proxy", func(t *testing.T) {
		s := &handlerConnectProxy{}
		snap := &ConfigSnapshot{}
		require.NoError(t, s.handleUpdate(ctx, UpdateEvent{CorrelationID: peeringTrustBundlesWatchID, Result: TestPeerTrustBundles(t)}, snap))
		require.NotEmpty(t, snap.ConnectProxy.InboundPeerTrustBundles)

		require.NoError(t, s.handleUpdate(ctx, UpdateEvent{CorrelationID: peeringTrustBundlesWatchID, Result: empty}, snap))
		require.Empty(t, snap.ConnectProxy.InboundPeerTrustBundles)
		require.True(t, snap.ConnectProxy.InboundPeerTrustBundlesSet)
	})

	t.Run("terminating gateway", func(t *testing.T) {
		s := &handlerTerminatingGateway{}
		snap := &ConfigSnapshot{}
		snap.TerminatingGateway.InboundPeerTrustBundles = make(map[structs.ServiceName][]*pbpeering.PeeringTrustBundle)
		id := peerTrustBundleIDPrefix + structs.NewServiceName("web", nil).String()
		require.NoError(t, s.handleUpdate(ctx, UpdateEvent{CorrelationID: id, Result: TestPeerTrustBundles(t)}, snap))
		require.Len(t, snap.TerminatingGateway.InboundPeerTrustBundles, 1)

		require.NoError(t, s.handleUpdate(ctx, UpdateEvent{CorrelationID: id, Result: empty}, snap))
		require.Empty(t, snap.TerminatingGateway.InboundPeerTrustBundles)
	})
}
