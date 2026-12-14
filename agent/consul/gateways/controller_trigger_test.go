// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package gateways

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/controller"
	"github.com/infrashift/openmiso/agent/consul/fsm"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// startingController starts each trigger in a goroutine at once, as the real
// controller does. It keeps the error of the trigger in err, and closes done
// when the trigger returns.
type startingController struct {
	noopController
	ctx  context.Context
	done chan struct{}
	err  error
}

func (c *startingController) AddTrigger(_ controller.Request, trigger func(ctx context.Context) error) {
	go func() {
		defer close(c.done)
		c.err = trigger(c.ctx)
	}()
}

// TestReconcileRoute_TriggerAfterAllReads checks that the route controller
// starts the trigger only after it reads the discovery chain of each service.
// The trigger reads the watch set. Before, the controller added the chains of
// the other services to the set after the trigger started. Run the test with
// -race to see that data race.
func TestReconcileRoute_TriggerAfterAllReads(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	publisher := stream.NewEventPublisher(time.Millisecond)
	go publisher.Run(ctx)
	f := fsm.NewFromDeps(fsm.Deps{
		Logger: logging.NewDiscard(),
		NewStateStore: func() *state.Store {
			return state.NewStateStoreWithEventPublisher(nil, publisher)
		},
		Publisher: publisher,
	})

	var index uint64
	updater := &Updater{
		UpdateWithStatus: func(entry structs.ControlledConfigEntry) error {
			index++
			_, err := f.State().EnsureConfigEntryWithStatusCAS(index, entry.GetRaftIndex().ModifyIndex, entry)
			return err
		},
		Update: func(entry structs.ConfigEntry) error {
			index++
			_, err := f.State().EnsureConfigEntryCAS(index, entry.GetRaftIndex().ModifyIndex, entry)
			return err
		},
	}

	meta := acl.DefaultEnterpriseMeta()
	names := []string{"svc-a", "svc-b", "svc-c", "svc-d", "svc-e", "svc-f"}
	services := make([]structs.TCPService, 0, len(names))
	for _, name := range names {
		services = append(services, structs.TCPService{Name: name})
		// An entry for each service gives each read its own watch channel.
		require.NoError(t, updater.Update(&structs.ServiceConfigEntry{
			Kind:     structs.ServiceDefaults,
			Name:     name,
			Protocol: "tcp",
		}))
	}
	route := &structs.TCPRouteConfigEntry{
		Kind:           structs.TCPRoute,
		Name:           "tcp-route",
		EnterpriseMeta: *meta,
		Services:       services,
	}
	require.NoError(t, updater.UpdateWithStatus(route))

	triggerCtx, stopTrigger := context.WithCancel(ctx)
	ctrl := &startingController{
		noopController: noopController{triggers: make(map[controller.Request]struct{})},
		ctx:            triggerCtx,
		done:           make(chan struct{}),
	}
	reconciler := apiGatewayReconciler{
		fsm:        f,
		logger:     hclog.NewNullLogger(),
		updater:    updater,
		controller: ctrl,
	}
	require.NoError(t, reconciler.Reconcile(ctx, controller.Request{
		Kind: structs.TCPRoute,
		Name: "tcp-route",
		Meta: meta,
	}))

	// Wait for the trigger, so that its read of the watch set is in the test.
	stopTrigger()
	select {
	case <-ctrl.done:
		// The trigger returns the error of the context when the test stops it.
		if ctrl.err != nil {
			require.ErrorIs(t, ctrl.err, context.Canceled)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the trigger did not return")
	}
}
