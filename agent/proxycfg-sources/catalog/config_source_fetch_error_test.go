// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package catalog

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/grpc-external/limiter"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// TestConfigSource_LaterFetchError checks that a fetch error after the first
// fetch does not block the cancel of the watch. Before, the sync goroutine
// stopped, and cleanup waited forever for it while it held the lock.
func TestConfigSource_LaterFetchError(t *testing.T) {
	serviceID := structs.NewServiceID("web-sidecar-proxy-1", nil)
	nodeName := "node-name"
	token := "token"

	store := testStateStore(t)
	register := func(kind structs.ServiceKind) {
		require.NoError(t, store.EnsureRegistration(0, &structs.RegisterRequest{
			Node: nodeName,
			Service: &structs.NodeService{
				ID:      serviceID.ID,
				Service: "web-sidecar-proxy",
				Port:    9999,
				Kind:    kind,
			},
		}))
	}
	register(structs.ServiceKindConnectProxy)

	session := newMockSession(t)
	session.On("Terminated").Return(make(limiter.SessionTerminatedChan))
	session.On("End").Return()
	lim := NewMockSessionLimiter(t)
	lim.On("BeginSession").Return(session, nil)

	mgr := NewConfigSource(&Config{
		Manager:        testConfigManager(t, serviceID, nodeName, token),
		LocalState:     testLocalState(t),
		Logger:         logging.NewDiscard(),
		GetStore:       func() Store { return store },
		SessionLimiter: lim,
	})
	t.Cleanup(mgr.Shutdown)

	snapCh, _, cancelWatch, err := mgr.Watch(serviceID, nodeName, token)
	require.NoError(t, err)
	select {
	case <-snapCh:
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for snapshot")
	}

	// A service that is not a proxy makes the next fetch fail.
	register(structs.ServiceKindTypical)
	time.Sleep(100 * time.Millisecond)

	cancelled := make(chan struct{})
	go func() {
		cancelWatch()
		close(cancelled)
	}()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancel of the watch did not return")
	}
}
