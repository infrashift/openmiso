// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// recordingHealth keeps the context of each health watch that it starts.
type recordingHealth struct {
	ctxs []context.Context
}

func (h *recordingHealth) Notify(ctx context.Context, _ *structs.ServiceSpecificRequest, _ string, _ chan<- UpdateEvent) error {
	h.ctxs = append(h.ctxs, ctx)
	return nil
}

// noopTrustBundle starts no watch.
type noopTrustBundle struct{}

func (noopTrustBundle) Notify(context.Context, *cachetype.TrustBundleReadRequest, string, chan<- UpdateEvent) error {
	return nil
}

// TestConnectProxy_PeeredUpstreamsWatchOnce checks the health watches of the
// imported peered services. An update starts a watch only for a new service.
// A service that goes away stops its watch. Before, each update started one
// more watch for each service, and no update stopped them.
func TestConnectProxy_PeeredUpstreamsWatchOnce(t *testing.T) {
	t.Parallel()

	health := &recordingHealth{}
	handler := &handlerConnectProxy{handlerState: handlerState{
		stateConfig: stateConfig{
			logger: logging.ToSlog(testutil.Logger(t)),
			source: &structs.QuerySource{Datacenter: "dc1"},
			dataSources: DataSources{
				Health:      health,
				TrustBundle: noopTrustBundle{},
			},
		},
	}}

	snap := &ConfigSnapshot{}
	snap.ConnectProxy.PeerUpstreamEndpoints = watch.NewMap[UpstreamID, structs.CheckServiceNodes]()
	snap.ConnectProxy.UpstreamPeerTrustBundles = watch.NewMap[PeerName, *pbpeering.PeeringTrustBundle]()
	snap.ConnectProxy.UpstreamConfig = make(map[UpstreamID]*structs.Upstream)
	snap.ConnectProxy.DiscoveryChain = make(map[UpstreamID]*structs.CompiledDiscoveryChain)
	// The local mesh gateway watch is not part of this test. Mark it as present.
	snap.ConnectProxy.WatchedLocalGWEndpoints = watch.NewMap[string, structs.CheckServiceNodes]()
	localGW := GatewayKey{Partition: "default", Datacenter: "dc1"}
	snap.ConnectProxy.WatchedLocalGWEndpoints.InitWatch(localGW.String(), nil)

	imported := &structs.IndexedPeeredServiceList{Services: []structs.PeeredServiceName{{
		ServiceName: structs.NewServiceName("db", nil),
		Peer:        "cluster-01",
	}}}
	update := func(list *structs.IndexedPeeredServiceList) {
		require.NoError(t, handler.handleUpdate(context.Background(), UpdateEvent{
			CorrelationID: peeredUpstreamsID,
			Result:        list,
		}, snap))
	}

	update(imported)
	update(imported)
	require.Len(t, health.ctxs, 1, "the second update must not start a new watch")
	require.NoError(t, health.ctxs[0].Err())

	update(&structs.IndexedPeeredServiceList{})
	require.Error(t, health.ctxs[0].Err(), "the watch of a removed service must stop")
}
