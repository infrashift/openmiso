// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// countingConfigEntry is a fake `ConfigEntry` data source. It counts the
// watches of each watch ID, and sends no updates.
type countingConfigEntry struct {
	watches map[string]int
}

func (c *countingConfigEntry) Notify(_ context.Context, _ *structs.ConfigEntryQuery, correlationID string, _ chan<- UpdateEvent) error {
	c.watches[correlationID]++
	return nil
}

// newTestAPIGateway returns an API gateway handler with fake data sources,
// and the snapshot from its initialize.
func newTestAPIGateway(t *testing.T, ctx context.Context) (*handlerAPIGateway, *countingConfigEntry, *ConfigSnapshot) {
	t.Helper()
	entries := &countingConfigEntry{watches: make(map[string]int)}
	srcs := NewTestDataSources().ToDataSources()
	srcs.ConfigEntry = entries

	h := &handlerAPIGateway{handlerState: handlerState{
		stateConfig: stateConfig{
			logger:      logging.NewDiscard(),
			source:      &structs.QuerySource{Datacenter: "dc1"},
			dataSources: srcs,
		},
		serviceInstance: serviceInstance{
			kind:    structs.ServiceKindAPIGateway,
			service: "gw",
			proxyID: ProxyID{ServiceID: structs.NewServiceID("gw", nil)},
		},
		ch: make(chan UpdateEvent, 16),
	}}
	snap, err := h.initialize(ctx)
	require.NoError(t, err)
	return h, entries, &snap
}

// sendGatewayEntry sends an update of a gateway config entry to the handler.
func sendGatewayEntry(t *testing.T, ctx context.Context, h *handlerAPIGateway, snap *ConfigSnapshot, id string, entry structs.ConfigEntry) {
	t.Helper()
	err := h.handleUpdate(ctx, UpdateEvent{
		CorrelationID: id,
		Result:        &structs.ConfigEntryResponse{Entry: entry},
	}, snap)
	require.NoError(t, err)
}

func testGatewayEntries(names ...string) (*structs.APIGatewayConfigEntry, *structs.BoundAPIGatewayConfigEntry) {
	gw := &structs.APIGatewayConfigEntry{Kind: structs.APIGateway, Name: "gw"}
	bound := &structs.BoundAPIGatewayConfigEntry{Kind: structs.BoundAPIGateway, Name: "gw"}
	for i, name := range names {
		gw.Listeners = append(gw.Listeners, structs.APIGatewayListener{
			Name:     name,
			Port:     8080 + i,
			Protocol: structs.ListenerProtocolHTTP,
		})
		bound.Listeners = append(bound.Listeners, structs.BoundAPIGatewayListener{Name: name})
	}
	return gw, bound
}

// TestHandleUpdate_APIGatewayRemovedListener verifies two things. First, a
// listener that an operator removes from the gateway goes out of the
// snapshot. Before, the snapshot kept it, so Envoy kept the old listener.
// Second, the handler watches the bound gateway only one time. Before, each
// update of the gateway added one more watch, and no code stopped them.
func TestHandleUpdate_APIGatewayRemovedListener(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, entries, snap := newTestAPIGateway(t, ctx)

	gw, bound := testGatewayEntries("a", "b")
	sendGatewayEntry(t, ctx, h, snap, apiGatewayConfigWatchID, gw)
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)
	require.Len(t, snap.APIGateway.Listeners, 2)
	require.Len(t, snap.APIGateway.BoundListeners, 2)

	gw, bound = testGatewayEntries("a")
	sendGatewayEntry(t, ctx, h, snap, apiGatewayConfigWatchID, gw)
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)
	require.Equal(t, []string{"a"}, slices.Sorted(maps.Keys(snap.APIGateway.Listeners)))
	require.Equal(t, []string{"a"}, slices.Sorted(maps.Keys(snap.APIGateway.BoundListeners)))

	require.Equal(t, 1, entries.watches[boundGatewayConfigWatchID])
}

// TestHandleUpdate_APIGatewayDetachedRoute verifies that the handler stops
// the discovery chain watch of an upstream when its only route goes off the
// gateway. Before, the watch stayed until an update of another route.
func TestHandleUpdate_APIGatewayDetachedRoute(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, _, snap := newTestAPIGateway(t, ctx)

	stopped := false
	uid := NewUpstreamIDFromServiceName(structs.NewServiceName("api", nil))
	snap.APIGateway.WatchedDiscoveryChains[uid] = func() { stopped = true }

	_, bound := testGatewayEntries()
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)

	require.True(t, stopped, "the watch of the unused upstream must stop")
	require.NotContains(t, snap.APIGateway.WatchedDiscoveryChains, uid)
}

// TestHandleUpdate_APIGatewayFileCertificate verifies that the snapshot gets the
// paths of a certificate in files. The snapshot loses them when no listener uses
// the certificate.
func TestHandleUpdate_APIGatewayFileCertificate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, entries, snap := newTestAPIGateway(t, ctx)

	ref := structs.ResourceReference{Kind: structs.FileSystemCertificate, Name: "cert"}
	_, bound := testGatewayEntries("a")
	bound.Listeners[0].Certificates = []structs.ResourceReference{ref}
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)
	require.Equal(t, 1, entries.watches[fileSystemCertificateConfigWatchID])
	require.Zero(t, entries.watches[inlineCertificateConfigWatchID])

	// The first event of an entry that does not exist has no entry.
	sendGatewayEntry(t, ctx, h, snap, fileSystemCertificateConfigWatchID, nil)
	_, ok := snap.APIGateway.FileCertificates.Get(ref)
	require.False(t, ok)

	entry := &structs.FileSystemCertificateConfigEntry{
		Kind: structs.FileSystemCertificate, Name: "cert", Certificate: "/certs/a.crt", PrivateKey: "/certs/a.key",
	}
	sendGatewayEntry(t, ctx, h, snap, fileSystemCertificateConfigWatchID, entry)
	got, ok := snap.APIGateway.FileCertificates.Get(ref)
	require.True(t, ok)
	require.Equal(t, entry, got)

	err := h.handleUpdate(ctx, UpdateEvent{
		CorrelationID: fileSystemCertificateConfigWatchID,
		Result:        &structs.ConfigEntryResponse{Entry: &structs.InlineCertificateConfigEntry{}},
	}, snap)
	require.ErrorContains(t, err, "invalid type for config entry")

	_, bound = testGatewayEntries("a")
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)
	_, ok = snap.APIGateway.FileCertificates.Get(ref)
	require.False(t, ok)
}

// TestHandleUpdate_APIGatewayDeletedEntries verifies that the gateway stops to
// serve its listeners and its routes after an operator deletes the
// api-gateway and the bound-api-gateway config entries. Before, the snapshot
// kept the old entries. The entry of the gateway must not be nil after the
// delete, because the xDS code reads it.
func TestHandleUpdate_APIGatewayDeletedEntries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h, _, snap := newTestAPIGateway(t, ctx)

	// Before the first entry, an empty response only marks the entry as
	// loaded.
	sendGatewayEntry(t, ctx, h, snap, apiGatewayConfigWatchID, nil)
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, nil)
	require.Nil(t, snap.APIGateway.GatewayConfig)
	require.True(t, snap.APIGateway.GatewayConfigLoaded)
	require.True(t, snap.APIGateway.BoundGatewayConfigLoaded)

	route := structs.ResourceReference{Kind: structs.HTTPRoute, Name: "route"}
	gw, bound := testGatewayEntries("a")
	bound.Listeners[0].Routes = []structs.ResourceReference{route}
	sendGatewayEntry(t, ctx, h, snap, apiGatewayConfigWatchID, gw)
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, bound)
	require.Len(t, snap.APIGateway.Listeners, 1)
	require.Len(t, snap.APIGateway.BoundListeners, 1)
	require.True(t, snap.APIGateway.HTTPRoutes.IsWatched(route))

	sendGatewayEntry(t, ctx, h, snap, apiGatewayConfigWatchID, nil)
	sendGatewayEntry(t, ctx, h, snap, boundGatewayConfigWatchID, nil)
	require.NotNil(t, snap.APIGateway.GatewayConfig)
	require.Equal(t, "gw", snap.APIGateway.GatewayConfig.Name)
	require.Empty(t, snap.APIGateway.Listeners)
	require.Empty(t, snap.APIGateway.BoundListeners)
	require.False(t, snap.APIGateway.HTTPRoutes.IsWatched(route))
}
