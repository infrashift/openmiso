// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"
)

// HclogAdapter is an hclog.InterceptLogger that writes to a Handler. The
// packages that still take an hclog.Logger use it until Phase 6b moves them
// to log/slog (ADR-0021). raft, raft-autopilot and raft-wal also take it.
type HclogAdapter struct {
	h       *Handler
	implied []interface{}
	sinks   *hclogSinks
}

// hclogSinks maps each hclog sink to its wrapper. All the adapters of one
// handler share it, so one adapter can remove the sink of another adapter.
type hclogSinks struct {
	mu sync.Mutex
	m  map[hclog.SinkAdapter]*hclogSink
}

// hclogSink gives the entries of a Handler to an hclog.SinkAdapter.
type hclogSink struct {
	s hclog.SinkAdapter
}

// Receive gives e to the hclog sink.
func (s *hclogSink) Receive(e *Entry) {
	s.s.Accept(e.Name, HclogLevel(e.Level), e.Message, attrsToArgs(e.Attrs)...)
}

// The adapter must have all the methods of the interface.
var _ hclog.InterceptLogger = (*HclogAdapter)(nil) // semscope: allow(NASA-P10-06) a compile-time interface check.

// NewHclogAdapter returns an hclog.InterceptLogger that writes to h.
func NewHclogAdapter(h *Handler) *HclogAdapter {
	return &HclogAdapter{h: h, sinks: &hclogSinks{m: map[hclog.SinkAdapter]*hclogSink{}}}
}

// Handler returns the handler of the adapter. A package that uses log/slog
// can make its logger with slog.New(a.Handler()).
func (a *HclogAdapter) Handler() *Handler {
	return a.h
}

// NewHclogStderr returns an hclog logger that writes the text format to the
// standard error at the info level, as hclog.New(nil) did. A command gives it
// to a package that still takes an hclog logger.
func NewHclogStderr() hclog.Logger {
	return NewHclogAdapter(NewHandler(os.Stderr, nil))
}

// NewHclogDiscard returns an hclog logger that writes nothing. A package
// that gives a logger to a library with an hclog API uses it, so that the
// package does not import go-hclog.
func NewHclogDiscard() hclog.Logger {
	return hclog.NewNullLogger()
}

// HandlerOf returns the handler of l, if l is an HclogAdapter. The monitor
// endpoint uses it while the agent keeps its logger as an hclog.Logger.
func HandlerOf(l hclog.Logger) (*Handler, bool) {
	a, ok := l.(*HclogAdapter)
	if !ok {
		return nil, false
	}
	return a.h, true
}

// Slog returns a slog.Logger that writes to the handler of the adapter.
func (a *HclogAdapter) Slog() *slog.Logger {
	return slog.New(a.h)
}

// Log writes a record at the hclog level level. args are key and value
// pairs, as in go-hclog.
func (a *HclogAdapter) Log(level hclog.Level, msg string, args ...interface{}) {
	l := SlogLevel(level)
	ctx := context.Background()
	if !a.h.Enabled(ctx, l) {
		return
	}
	r := slog.NewRecord(time.Now(), l, msg, 0)
	r.AddAttrs(argsToAttrs(args)...)
	_ = a.h.Handle(ctx, r) //nolint:errcheck // Handle always returns nil. semscope: allow(NASA-P10-07) Handle always returns nil.
}

// Trace writes a record at the trace level.
func (a *HclogAdapter) Trace(msg string, args ...interface{}) { a.Log(hclog.Trace, msg, args...) }

// Debug writes a record at the debug level.
func (a *HclogAdapter) Debug(msg string, args ...interface{}) { a.Log(hclog.Debug, msg, args...) }

// Info writes a record at the info level.
func (a *HclogAdapter) Info(msg string, args ...interface{}) { a.Log(hclog.Info, msg, args...) }

// Warn writes a record at the warn level.
func (a *HclogAdapter) Warn(msg string, args ...interface{}) { a.Log(hclog.Warn, msg, args...) }

// Error writes a record at the error level.
func (a *HclogAdapter) Error(msg string, args ...interface{}) { a.Log(hclog.Error, msg, args...) }

// IsTrace reports whether the level of the handler is trace.
func (a *HclogAdapter) IsTrace() bool { return a.h.Level().Level() <= LevelTrace }

// IsDebug reports whether the level of the handler is debug or lower.
func (a *HclogAdapter) IsDebug() bool { return a.h.Level().Level() <= slog.LevelDebug }

// IsInfo reports whether the level of the handler is info or lower.
func (a *HclogAdapter) IsInfo() bool { return a.h.Level().Level() <= slog.LevelInfo }

// IsWarn reports whether the level of the handler is warn or lower.
func (a *HclogAdapter) IsWarn() bool { return a.h.Level().Level() <= slog.LevelWarn }

// IsError reports whether the level of the handler is error or lower.
func (a *HclogAdapter) IsError() bool { return a.h.Level().Level() <= slog.LevelError }

// ImpliedArgs returns the key and value pairs that With added.
func (a *HclogAdapter) ImpliedArgs() []interface{} { return a.implied }

// With returns a logger that adds the key and value pairs args to each
// record.
func (a *HclogAdapter) With(args ...interface{}) hclog.Logger {
	h, ok := a.h.WithAttrs(argsToAttrs(args)).(*Handler)
	if !ok {
		h = a.h
	}
	implied := make([]interface{}, 0, len(a.implied)+len(args))
	implied = append(implied, a.implied...)
	implied = append(implied, args...)
	return &HclogAdapter{h: h, implied: implied, sinks: a.sinks}
}

// Name returns the name of the logger.
func (a *HclogAdapter) Name() string { return a.h.Name() }

// Named returns a logger with the name name after the current name.
func (a *HclogAdapter) Named(name string) hclog.Logger { return a.NamedIntercept(name) }

// ResetNamed returns a logger with the name name in place of the current
// name.
func (a *HclogAdapter) ResetNamed(name string) hclog.Logger { return a.ResetNamedIntercept(name) }

// NamedIntercept returns a logger with the name name after the current name.
func (a *HclogAdapter) NamedIntercept(name string) hclog.InterceptLogger {
	return &HclogAdapter{h: a.h.Named(name), implied: a.implied, sinks: a.sinks}
}

// ResetNamedIntercept returns a logger with the name name in place of the
// current name.
func (a *HclogAdapter) ResetNamedIntercept(name string) hclog.InterceptLogger {
	return &HclogAdapter{h: a.h.ResetNamed(name), implied: a.implied, sinks: a.sinks}
}

// SetLevel sets the level of the handler. The change has an effect on all
// the loggers of the handler.
func (a *HclogAdapter) SetLevel(level hclog.Level) { a.h.Level().Set(SlogLevel(level)) }

// GetLevel returns the level of the handler.
func (a *HclogAdapter) GetLevel() hclog.Level { return HclogLevel(a.h.Level().Level()) }

// StandardLogger returns a log.Logger that writes each line to this logger.
func (a *HclogAdapter) StandardLogger(opts *hclog.StandardLoggerOptions) *log.Logger {
	return log.New(a.StandardWriter(opts), "", 0)
}

// StandardWriter returns a writer that writes each line to this logger.
// With InferLevels, a level tag such as "[WARN]" at the start of the line
// sets the level of the record.
func (a *HclogAdapter) StandardWriter(opts *hclog.StandardLoggerOptions) io.Writer {
	if opts == nil {
		opts = &hclog.StandardLoggerOptions{}
	}
	return &stdlogWriter{a: a, opts: *opts}
}

// StandardLoggerIntercept is StandardLogger. The sinks get all the records.
func (a *HclogAdapter) StandardLoggerIntercept(opts *hclog.StandardLoggerOptions) *log.Logger {
	return a.StandardLogger(opts)
}

// StandardWriterIntercept is StandardWriter. The sinks get all the records.
func (a *HclogAdapter) StandardWriterIntercept(opts *hclog.StandardLoggerOptions) io.Writer {
	return a.StandardWriter(opts)
}

// RegisterSink adds an hclog sink. The sink gets each record, at each level.
func (a *HclogAdapter) RegisterSink(sink hclog.SinkAdapter) {
	a.sinks.mu.Lock()
	defer a.sinks.mu.Unlock()
	if _, ok := a.sinks.m[sink]; ok {
		return
	}
	w := &hclogSink{s: sink}
	a.sinks.m[sink] = w
	a.h.RegisterSink(w)
}

// DeregisterSink removes an hclog sink.
func (a *HclogAdapter) DeregisterSink(sink hclog.SinkAdapter) {
	a.sinks.mu.Lock()
	defer a.sinks.mu.Unlock()
	w, ok := a.sinks.m[sink]
	if !ok {
		return
	}
	delete(a.sinks.m, sink)
	a.h.DeregisterSink(w)
}

// stdlogWriter gives each line of a log.Logger to an HclogAdapter.
type stdlogWriter struct {
	a    *HclogAdapter
	opts hclog.StandardLoggerOptions
}

// Write logs p as one record. It always returns len(p) and no error.
func (w *stdlogWriter) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), " \t\r\n")
	level := hclog.Info
	if w.opts.ForceLevel != hclog.NoLevel {
		level = w.opts.ForceLevel
	}
	if w.opts.InferLevels || w.opts.InferLevelsWithTimestamp {
		if l, rest, ok := inferLevel(line, w.opts.InferLevelsWithTimestamp); ok {
			level, line = l, rest
		}
	}
	w.a.Log(level, line)
	return len(p), nil
}

// inferLevel finds a level tag such as "[WARN]" at the start of line. With
// afterTimestamp, a time stamp can come before the tag. It returns the level
// and the text after the tag.
func inferLevel(line string, afterTimestamp bool) (hclog.Level, string, bool) {
	start := 0
	if afterTimestamp {
		start = strings.IndexByte(line, '[')
		if start < 0 {
			return hclog.NoLevel, line, false
		}
	}
	tags := []struct {
		tag   string
		level hclog.Level
	}{
		{"[TRACE]", hclog.Trace},
		{"[DEBUG]", hclog.Debug},
		{"[INFO]", hclog.Info},
		{"[WARN]", hclog.Warn},
		{"[ERROR]", hclog.Error},
		{"[ERR]", hclog.Error},
	}
	rest := line[start:]
	for _, t := range tags {
		if strings.HasPrefix(rest, t.tag) {
			return t.level, strings.TrimSpace(rest[len(t.tag):]), true
		}
	}
	return hclog.NoLevel, line, false
}

// SlogLevel returns the slog level of an hclog level. NoLevel gives
// slog.LevelInfo, as the default level of go-hclog.
func SlogLevel(l hclog.Level) slog.Level {
	switch l {
	case hclog.Trace:
		return LevelTrace
	case hclog.Debug:
		return slog.LevelDebug
	case hclog.Warn:
		return slog.LevelWarn
	case hclog.Error:
		return slog.LevelError
	case hclog.Off:
		return LevelOff
	default:
		return slog.LevelInfo
	}
}

// HclogLevel returns the hclog level of an slog level.
func HclogLevel(l slog.Level) hclog.Level {
	switch {
	case l >= LevelOff:
		return hclog.Off
	case l >= slog.LevelError:
		return hclog.Error
	case l >= slog.LevelWarn:
		return hclog.Warn
	case l >= slog.LevelInfo:
		return hclog.Info
	case l >= slog.LevelDebug:
		return hclog.Debug
	default:
		return hclog.Trace
	}
}

// argsToAttrs changes hclog key and value pairs to slog attributes. A key
// that is not a string gives its text. A value with no key gets the key
// EXTRA_VALUE_AT_END, as in go-hclog.
func argsToAttrs(args []interface{}) []slog.Attr {
	attrs := make([]slog.Attr, 0, (len(args)+1)/2)
	for i := 0; i+1 < len(args); i += 2 {
		key, ok := args[i].(string)
		if !ok {
			key = fmt.Sprint(args[i])
		}
		attrs = append(attrs, slog.Any(key, hclogValue(args[i+1])))
	}
	if len(args)%2 == 1 {
		attrs = append(attrs, slog.Any(missingKey, hclogValue(args[len(args)-1])))
	}
	return attrs
}

// prefixedNumber is a number that the text format writes with a prefix,
// for example 0xff. The JSON format writes the number, as go-hclog does.
type prefixedNumber struct {
	n    uint64
	text string
}

// String returns the text with the prefix.
func (p prefixedNumber) String() string { return p.text }

// MarshalJSON returns the number.
func (p prefixedNumber) MarshalJSON() ([]byte, error) {
	return strconv.AppendUint(nil, p.n, 10), nil
}

// newPrefixedNumber returns n with the prefix in the base. go-hclog
// changes n to uint64 in the same way, so a negative n gives a large number.
func newPrefixedNumber(n int, prefix string, base int) prefixedNumber {
	u := uint64(n) //nolint:gosec // G115: go-hclog makes the same conversion.
	return prefixedNumber{n: u, text: prefix + strconv.FormatUint(u, base)}
}

// hclogValue returns the value of the special hclog value types: Fmt gives
// its formatted text, and Hex, Octal and Binary give a prefixedNumber.
// Quote gives its string. The other values do not change.
func hclogValue(v interface{}) interface{} {
	switch st := v.(type) {
	case hclog.Format:
		if len(st) == 0 {
			return ""
		}
		f, ok := st[0].(string)
		if !ok {
			return fmt.Sprint(st...)
		}
		return fmt.Sprintf(f, st[1:]...)
	case hclog.Hex:
		return newPrefixedNumber(int(st), "0x", 16)
	case hclog.Octal:
		return newPrefixedNumber(int(st), "0", 8)
	case hclog.Binary:
		return newPrefixedNumber(int(st), "0b", 2)
	case hclog.Quote:
		return string(st)
	default:
		return v
	}
}

// attrsToArgs changes slog attributes to hclog key and value pairs.
func attrsToArgs(attrs []slog.Attr) []interface{} {
	args := make([]interface{}, 0, 2*len(attrs))
	for _, a := range attrs {
		args = append(args, a.Key, a.Value.Resolve().Any())
	}
	return args
}
