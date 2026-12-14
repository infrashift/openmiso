// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// TestHandleUpdate_DeletedDestinationConfig verifies that a connect proxy
// accepts an empty response for the service-defaults of a destination. This
// occurs when an operator deletes the config entry. Before, the error path
// called a method on the nil entry and panicked, and the panic stopped the
// state of the proxy.
func TestHandleUpdate_DeletedDestinationConfig(t *testing.T) {
	svc := structs.NewServiceName("external", nil)
	uid := NewUpstreamIDFromServiceName(svc)

	h := &handlerConnectProxy{handlerState: handlerState{
		stateConfig:     stateConfig{logger: logging.NewDiscard()},
		serviceInstance: serviceInstance{kind: structs.ServiceKindConnectProxy},
	}}
	snap := &ConfigSnapshot{Kind: structs.ServiceKindConnectProxy}
	snap.ConnectProxy.DestinationsUpstream = watch.NewMap[UpstreamID, *structs.ServiceConfigEntry]()
	snap.ConnectProxy.DestinationsUpstream.InitWatch(uid, nil)

	update := func(entry structs.ConfigEntry) {
		t.Helper()
		err := h.handleUpdate(context.Background(), UpdateEvent{
			CorrelationID: DestinationConfigEntryID + svc.String(),
			Result:        &structs.ConfigEntryResponse{Entry: entry},
		}, snap)
		require.NoError(t, err)
	}

	update(&structs.ServiceConfigEntry{
		Kind:        structs.ServiceDefaults,
		Name:        svc.Name,
		Destination: &structs.DestinationConfig{Addresses: []string{"192.0.2.10"}, Port: 443},
	})
	got, ok := snap.ConnectProxy.DestinationsUpstream.Get(uid)
	require.True(t, ok)
	require.NotNil(t, got.Destination)

	// The deleted entry removes the destination, but keeps the watch.
	update(nil)
	got, ok = snap.ConnectProxy.DestinationsUpstream.Get(uid)
	require.True(t, ok)
	require.NotNil(t, got)
	require.Nil(t, got.Destination)
}
