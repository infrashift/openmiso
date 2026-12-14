// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logdrop

import (
	"bytes"
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

// syncBuffer is a bytes.Buffer that the goroutine of the handler and the
// test can use at the same time.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestHandler_WritesToTheNextHandler(t *testing.T) {
	var out syncBuffer
	next := slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})
	h := NewHandler(t.Context(), 10, next, func(slog.Record) { t.Error("the handler dropped a record") })

	slog.New(h).With("test", 0).Info("hello")

	retry.Run(t, func(r *retry.R) {
		require.Contains(r, out.String(), "msg=hello test=0")
	})
}

func TestHandler_DropsWhenTheChannelIsFull(t *testing.T) {
	var dropped []string
	h := newHandler(1, slog.NewTextHandler(&bytes.Buffer{}, nil), func(r slog.Record) {
		dropped = append(dropped, r.Message)
	})
	l := slog.New(h)

	l.Info("first")
	l.Info("second")

	require.Equal(t, []string{"second"}, dropped)
	require.Len(t, h.logCh, 1)
}

func TestHandler_EnabledUsesTheNextHandler(t *testing.T) {
	h := newHandler(1, slog.NewTextHandler(&bytes.Buffer{}, nil), func(slog.Record) {})
	require.False(t, h.Enabled(context.Background(), slog.LevelDebug))
	require.True(t, h.Enabled(context.Background(), slog.LevelWarn))
}
