// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// panicHandler keeps the context of its watches, and panics on each update.
// The panic comes from the nil snap, as a bug in a handler can cause.
type panicHandler struct {
	ctx  context.Context
	snap *ConfigSnapshot
}

func (h *panicHandler) initialize(ctx context.Context) (ConfigSnapshot, error) {
	h.ctx = ctx
	return ConfigSnapshot{}, nil
}

func (h *panicHandler) handleUpdate(context.Context, UpdateEvent, *ConfigSnapshot) error {
	h.snap.Kind = ""
	return errors.New("not reached")
}

// TestState_StopAfterPanicCancelsWatches checks that the watches of a state
// stop when the run loop of the state stops after a panic. Before, nothing
// cancelled their context, and a later Close did nothing.
func TestState_StopAfterPanicCancelsWatches(t *testing.T) {
	t.Parallel()

	handler := &panicHandler{}
	s := &state{
		logger:      logging.ToSlog(testutil.Logger(t)),
		handler:     handler,
		ch:          make(chan UpdateEvent, 1),
		snapCh:      make(chan ConfigSnapshot, 1),
		reqCh:       make(chan chan *ConfigSnapshot, 1),
		doneCh:      make(chan struct{}),
		rateLimiter: rate.NewLimiter(rate.Inf, 1),
	}
	_, err := s.Watch()
	require.NoError(t, err)

	s.ch <- UpdateEvent{CorrelationID: "test"}

	select {
	case <-s.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("the run loop did not stop")
	}
	select {
	case <-handler.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the watches did not stop")
	}
}
