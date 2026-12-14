// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package logdrop gives a slog.Handler that does not block the caller. It
// puts each record in a buffered channel, and a goroutine writes the records.
// When the channel is full, the handler drops the record.
package logdrop

import (
	"context"
	"log/slog"

	"github.com/infrashift/openmiso/lib/assert"
)

// entry is one record and the handler that writes it.
type entry struct {
	next slog.Handler
	r    slog.Record
}

// Handler is a slog.Handler that puts each record in a buffered channel. A
// goroutine gives the records to the next handler. When the channel is full,
// Handle drops the record and calls dropFn.
type Handler struct {
	next   slog.Handler
	logCh  chan entry
	dropFn func(r slog.Record) // semscope: allow(NASA-P10-09) the caller counts the dropped records.
}

// NewHandler returns a Handler with a channel of depth records, and starts
// the goroutine that writes them to next. dropFn gets each record that the
// handler drops or that next cannot write. Cancel ctx to stop the goroutine.
func NewHandler(ctx context.Context, depth int, next slog.Handler, dropFn func(r slog.Record)) *Handler { // semscope: allow(NASA-P10-09) the caller counts the dropped records.
	h := newHandler(depth, next, dropFn)
	go h.consume(ctx)
	return h
}

// newHandler returns a Handler with no goroutine. The tests use it to fill
// the channel.
func newHandler(depth int, next slog.Handler, dropFn func(r slog.Record)) *Handler { // semscope: allow(NASA-P10-09) the caller counts the dropped records.
	assert.That(depth > 0, "logdrop: the depth must be more than 0")
	assert.That(next != nil, "logdrop: the next handler cannot be nil")
	assert.That(dropFn != nil, "logdrop: dropFn cannot be nil")
	return &Handler{next: next, logCh: make(chan entry, depth), dropFn: dropFn}
}

// Enabled tells if the next handler writes records at level.
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle puts a copy of r in the channel. When the channel is full, it calls
// dropFn. It does not block.
func (h *Handler) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // hugeParam: slog.Handler gives the record by value.
	select {
	case h.logCh <- entry{next: h.next, r: r.Clone()}:
	default:
		h.dropFn(r)
	}
	return nil
}

// WithAttrs returns a Handler that adds attrs to each record. It shares the
// channel and the goroutine of h.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &Handler{next: h.next.WithAttrs(attrs), logCh: h.logCh, dropFn: h.dropFn}
}

// WithGroup returns a Handler that puts the next attributes in the group
// name. It shares the channel and the goroutine of h.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{next: h.next.WithGroup(name), logCh: h.logCh, dropFn: h.dropFn}
}

// consume writes the records of the channel until ctx ends.
func (h *Handler) consume(ctx context.Context) {
	// semscope: allow(NASA-P10-02) the loop runs until ctx ends
	for {
		select {
		case e := <-h.logCh:
			if err := e.next.Handle(ctx, e.r); err != nil {
				h.dropFn(e.r)
			}
		case <-ctx.Done():
			return
		}
	}
}
