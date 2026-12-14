// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"

	"github.com/hashicorp/go-hclog"

	"github.com/infrashift/openmiso/lib/assert"
)

// ToSlog returns a slog.Logger that writes to l. For an HclogAdapter it
// uses the handler of the adapter. For another hclog logger, for example a
// test logger of sdk/testutil, it sends each record to l. The packages that
// Phase 6b moves to log/slog use it while their callers keep an hclog
// logger (ADR-0021).
func ToSlog(l hclog.Logger) *slog.Logger {
	assert.That(l != nil, "logging.ToSlog: the logger cannot be nil")
	if a, ok := l.(*HclogAdapter); ok {
		return slog.New(a.h)
	}
	return slog.New(&hclogHandler{l: l})
}

// ToHclog returns an hclog logger that writes to l. A package that uses
// log/slog gives it to a library with an hclog API, for example
// consul-awsauth. For a logger of a Handler it returns an HclogAdapter. For a
// logger that ToSlog made, it returns the hclog logger under it. For another
// handler, the hclog logger writes each formatted line to l at the info level.
func ToHclog(l *slog.Logger) hclog.Logger {
	assert.That(l != nil, "logging.ToHclog: the logger cannot be nil")
	switch h := l.Handler().(type) {
	case *Handler:
		return NewHclogAdapter(h)
	case *hclogHandler:
		if h.group == "" {
			return h.l
		}
	}
	return hclog.FromStandardLogger(slog.NewLogLogger(l.Handler(), slog.LevelInfo),
		&hclog.LoggerOptions{Level: hclog.Trace, DisableTime: true})
}

// NewStdLogger returns a standard library logger that writes to l. It gets
// the level of each line from a prefix such as "[DEBUG]" or "[WARN]", as
// the standard loggers of hclog with InferLevels did. A line with no prefix
// goes out at the info level. A package gives it to a library that takes a
// *log.Logger, for example go-discover.
func NewStdLogger(l *slog.Logger) *log.Logger {
	return ToHclog(l).StandardLogger(&hclog.StandardLoggerOptions{InferLevels: true})
}

// Named returns a logger with the name name after the name of l, for
// example "agent.server". A logger that has no name gets an attribute
// "@module" with the name.
func Named(l *slog.Logger, name string) *slog.Logger {
	assert.That(l != nil, "logging.Named: the logger cannot be nil")
	switch h := l.Handler().(type) {
	case *Handler:
		return slog.New(h.Named(name))
	case *hclogHandler:
		return slog.New(h.named(name))
	case namer:
		return slog.New(h.Named(name))
	default:
		return l.With("@module", name)
	}
}

// namer is a handler that keeps a logger name of its own, for example the
// test handler of sdk/testutil. That module cannot import this package.
type namer interface {
	Named(name string) slog.Handler
	ResetNamed(name string) slog.Handler
}

// ResetNamed returns a logger with the name name in place of the name of l.
// A logger that has no name gets an attribute "@module" with the name.
func ResetNamed(l *slog.Logger, name string) *slog.Logger {
	assert.That(l != nil, "logging.ResetNamed: the logger cannot be nil")
	switch h := l.Handler().(type) {
	case *Handler:
		return slog.New(h.ResetNamed(name))
	case *hclogHandler:
		return slog.New(&hclogHandler{l: h.l.ResetNamed(name), group: h.group})
	case namer:
		return slog.New(h.ResetNamed(name))
	default:
		return l.With("@module", name)
	}
}

// SetLevel sets the level of the handler of l. The change applies to each
// logger that shares the handler. It returns false when the handler of l has
// no level to set.
func SetLevel(l *slog.Logger, level slog.Level) bool {
	assert.That(l != nil, "logging.SetLevel: the logger cannot be nil")
	switch h := l.Handler().(type) {
	case *Handler:
		h.Level().Set(level)
		return true
	case *hclogHandler:
		h.l.SetLevel(HclogLevel(level))
		return true
	default:
		return false
	}
}

// Trace writes a record at LevelTrace. slog.Logger has no Trace method.
func Trace(ctx context.Context, l *slog.Logger, msg string, args ...any) {
	l.Log(ctx, LevelTrace, msg, args...)
}

// NewStderr returns a logger that writes the text format to the standard
// error at the info level. It replaces hclog.New(nil) and hclog.Default.
func NewStderr() *slog.Logger {
	return slog.New(NewHandler(os.Stderr, nil))
}

// NewDiscard returns a logger that writes nothing. It replaces
// hclog.NewNullLogger.
func NewDiscard() *slog.Logger {
	level := new(slog.LevelVar)
	level.Set(LevelOff)
	return slog.New(NewHandler(io.Discard, &HandlerOptions{Level: level}))
}

// hclogHandler is a slog.Handler that sends each record to an hclog logger.
type hclogHandler struct {
	l     hclog.Logger
	group string
}

// Enabled reports whether l writes a record at level lv.
func (h *hclogHandler) Enabled(_ context.Context, lv slog.Level) bool {
	return HclogLevel(lv) >= h.l.GetLevel()
}

// Handle sends the record to l.
func (h *hclogHandler) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // hugeParam: slog.Handler gives the record by value.
	attrs := make([]slog.Attr, 0, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	h.l.Log(HclogLevel(r.Level), r.Message, h.args(attrs)...)
	return nil
}

// WithAttrs returns a handler whose hclog logger adds attrs to each record.
func (h *hclogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &hclogHandler{l: h.l.With(h.args(attrs)...), group: h.group}
}

// WithGroup returns a handler that puts the keys of the later attributes in
// the group name.
func (h *hclogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &hclogHandler{l: h.l, group: h.group + name + "."}
}

// named returns a handler whose hclog logger has the name name after the
// current name.
func (h *hclogHandler) named(name string) *hclogHandler {
	return &hclogHandler{l: h.l.Named(name), group: h.group}
}

// args returns the attributes as hclog key and value pairs, with the group
// prefix of the handler.
func (h *hclogHandler) args(attrs []slog.Attr) []interface{} {
	flat := flattenAttrs(attrs)
	args := make([]interface{}, 0, 2*len(flat))
	for _, fa := range flat {
		args = append(args, h.group+fa.key, fa.value.Any())
	}
	return args
}
