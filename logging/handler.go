// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/infrashift/openmiso/lib/assert"
)

// LevelTrace is the level below slog.LevelDebug. go-hclog has this level,
// and log/slog does not.
const LevelTrace slog.Level = slog.LevelDebug - 4

// LevelOff is a level above all the levels of a record. A handler at this
// level writes no record.
const LevelOff slog.Level = slog.LevelError + 1000

// Entry is one log record, with the name of the logger and all the
// attributes. A Handler gives each entry to its sinks.
type Entry struct {
	Time    time.Time
	Level   slog.Level
	Name    string
	Message string
	Attrs   []slog.Attr
}

// Sink gets each entry of a Handler, at each level. The level of the
// handler does not filter the entries of a sink. The monitor endpoint uses
// a sink to send the log to a client.
type Sink interface {
	Receive(e *Entry)
}

// HandlerOptions are the options of NewHandler.
type HandlerOptions struct {
	// Level is the minimum level of the records that the handler writes. If
	// it is nil, the handler makes a new level at slog.LevelInfo.
	Level *slog.LevelVar

	// JSON selects the JSON format. Else the handler writes the text format.
	JSON bool

	// Name is the name of the logger, for example "agent".
	Name string

	// TimeFormat is the time format of the text format. If it is empty, the
	// handler uses the format of go-hclog. Tests use a shorter format.
	TimeFormat string
}

// handlerCore is the state that a Handler shares with all the handlers that
// it makes: the output, the level and the sinks.
type handlerCore struct {
	mu         sync.Mutex
	out        io.Writer
	json       bool
	timeFormat string
	level      *slog.LevelVar

	sinkMu    sync.Mutex
	sinks     []Sink
	sinkCount atomic.Int32
}

// Handler is the slog handler of the agent. It writes the text format or the
// JSON format of go-hclog, so the log lines stay the same. It also keeps the
// name of the logger and gives each entry to the sinks.
type Handler struct {
	core  *handlerCore
	name  string
	attrs []slog.Attr
	group string
}

// NewHandler returns a Handler that writes to out.
func NewHandler(out io.Writer, opts *HandlerOptions) *Handler {
	assert.That(out != nil, "logging.NewHandler: out cannot be nil")
	if opts == nil {
		opts = &HandlerOptions{}
	}
	level := opts.Level
	if level == nil {
		level = new(slog.LevelVar)
	}
	timeFormat := opts.TimeFormat
	if timeFormat == "" {
		timeFormat = timeFormatText
	}
	return &Handler{
		core: &handlerCore{out: out, json: opts.JSON, timeFormat: timeFormat, level: level},
		name: opts.Name,
	}
}

// Enabled reports whether the handler handles a record at level l. It is
// true when l is at the level of the handler or above, or when the handler
// has a sink.
func (h *Handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.core.level.Level() || h.core.sinkCount.Load() > 0
}

// Handle writes the record if its level is at the level of the handler or
// above. Then it gives the record to each sink.
func (h *Handler) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // hugeParam: slog.Handler gives the record by value.
	attrs := make([]slog.Attr, 0, len(h.attrs)+r.NumAttrs())
	attrs = append(attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, h.qualify(a))
		return true
	})
	e := &Entry{Time: r.Time, Level: r.Level, Name: h.name, Message: r.Message, Attrs: attrs}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}

	if r.Level >= h.core.level.Level() {
		h.core.write(format(e, h.core.json, h.core.timeFormat))
	}
	h.core.sendToSinks(e)
	return nil
}

// WithAttrs returns a handler that adds attrs to each record.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	h2 := h.clone()
	for _, a := range attrs {
		h2.attrs = append(h2.attrs, h.qualify(a))
	}
	return h2
}

// WithGroup returns a handler that puts the keys of the later attributes in
// the group name. The keys get the prefix "name.".
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := h.clone()
	h2.group = h.group + name + "."
	return h2
}

// Named returns a handler with the name name after the current name, for
// example "agent.server".
func (h *Handler) Named(name string) *Handler {
	h2 := h.clone()
	if h.name != "" && name != "" {
		h2.name = h.name + "." + name
	} else if name != "" {
		h2.name = name
	}
	return h2
}

// ResetNamed returns a handler with the name name in place of the current
// name.
func (h *Handler) ResetNamed(name string) *Handler {
	h2 := h.clone()
	h2.name = name
	return h2
}

// Name returns the name of the handler.
func (h *Handler) Name() string {
	return h.name
}

// Level returns the level of the handler. All the handlers that one
// NewHandler call made share the level, so a change has an effect on all of
// them.
func (h *Handler) Level() *slog.LevelVar {
	return h.core.level
}

// RegisterSink adds the sink s. A sink that is already registered stays
// registered one time.
func (h *Handler) RegisterSink(s Sink) {
	c := h.core
	c.sinkMu.Lock()
	defer c.sinkMu.Unlock()
	if slices.Contains(c.sinks, s) {
		return
	}
	c.sinks = append(c.sinks, s)
	c.sinkCount.Store(int32(len(c.sinks))) //nolint:gosec // G115: the number of sinks is small.
}

// DeregisterSink removes the sink s.
func (h *Handler) DeregisterSink(s Sink) {
	c := h.core
	c.sinkMu.Lock()
	defer c.sinkMu.Unlock()
	c.sinks = slices.DeleteFunc(c.sinks, func(x Sink) bool { return x == s })
	c.sinkCount.Store(int32(len(c.sinks))) //nolint:gosec // G115: the number of sinks is small.
}

// clone returns a copy of h that shares the core.
func (h *Handler) clone() *Handler {
	return &Handler{
		core:  h.core,
		name:  h.name,
		attrs: slices.Clip(h.attrs),
		group: h.group,
	}
}

// qualify adds the group prefix of the handler to the key of a.
func (h *Handler) qualify(a slog.Attr) slog.Attr {
	if h.group == "" {
		return a
	}
	a.Key = h.group + a.Key
	return a
}

// write writes one formatted line. It ignores the write error. A failed
// write must not stop the agent or the other outputs.
func (c *handlerCore) write(line []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.out.Write(line) //nolint:errcheck // The log output has no place to report its own error. semscope: allow(NASA-P10-07) the log output has no place to report its own error.
}

// sendToSinks gives e to each sink. It calls the sinks outside the lock, so a
// sink can log without a deadlock.
func (c *handlerCore) sendToSinks(e *Entry) {
	if c.sinkCount.Load() == 0 {
		return
	}
	c.sinkMu.Lock()
	sinks := slices.Clone(c.sinks)
	c.sinkMu.Unlock()
	for _, s := range sinks {
		s.Receive(e)
	}
}
