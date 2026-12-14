// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// LevelTrace is the trace level of the test loggers. It has the value of
// logging.LevelTrace of the root module, which the sdk module cannot import.
const LevelTrace slog.Level = slog.LevelDebug - 4

// TestLogLevel comes from the TEST_LOG_LEVEL environment variable. Tests use
// it to set the level of a logger. It is slog.LevelWarn when the variable is
// not set, or when its value is not a level name.
var TestLogLevel = testLogLevel()

func testLogLevel() slog.Level {
	level, ok := parseLevel(os.Getenv("TEST_LOG_LEVEL"))
	if ok {
		return level
	}
	return slog.LevelWarn
}

// parseLevel returns the level of a name such as "trace" or "WARN".
func parseLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trace":
		return LevelTrace, true
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error", "err":
		return slog.LevelError, true
	default:
		return 0, false
	}
}

// Logger returns a logger at the trace level with the name of the test. It
// writes to a log buffer of the test (see NewLogBuffer).
func Logger(t TestingTB) *slog.Logger {
	return LoggerWithOutput(t, NewLogBuffer(t))
}

// LoggerWithOutput returns a logger at the trace level with the name of the
// test. It writes the text format of go-hclog to output.
func LoggerWithOutput(t TestingTB, output io.Writer) *slog.Logger {
	return slog.New(&testHandler{out: &lockedWriter{w: output}, name: t.Name(), level: LevelTrace})
}

// lockedWriter writes one line at a time, so that two loggers of one output
// do not mix their lines.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (lw *lockedWriter) write(p []byte) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	// A test log line that cannot go out is not an error of the test.
	if _, err := lw.w.Write(p); err != nil {
		return
	}
}

// testHandler is a slog.Handler that writes the text format of go-hclog:
// the time, the level, the name, the message and the attributes.
type testHandler struct {
	out   *lockedWriter
	name  string
	level slog.Level
	attrs []slog.Attr
	group string
}

// Enabled tells if the handler writes records at level.
func (h *testHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

// Handle writes one line for r.
func (h *testHandler) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // hugeParam: slog.Handler gives the record by value.
	var b strings.Builder
	b.WriteString(r.Time.Format("2006-01-02T15:04:05.000Z0700"))
	b.WriteString(" ")
	b.WriteString(levelLabel(r.Level))
	if h.name != "" {
		b.WriteString(" " + h.name + ":")
	}
	b.WriteString(" " + r.Message)
	if len(h.attrs) > 0 || r.NumAttrs() > 0 {
		b.WriteString(":")
	}
	for _, a := range h.attrs {
		writeAttr(&b, "", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		writeAttr(&b, h.group, a)
		return true
	})
	b.WriteString("\n")
	h.out.write([]byte(b.String()))
	return nil
}

// WithAttrs returns a handler that adds attrs to each line.
func (h *testHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h2 := *h
	h2.attrs = make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	h2.attrs = append(h2.attrs, h.attrs...)
	for _, a := range attrs {
		h2.attrs = append(h2.attrs, slog.Attr{Key: h.group + a.Key, Value: a.Value})
	}
	return &h2
}

// WithGroup returns a handler that puts the next attributes in the group
// name.
func (h *testHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	h2 := *h
	h2.group = h.group + name + "."
	return &h2
}

// Named returns a handler with the name name after the current name. The
// logging package of the root module calls it for logging.Named.
func (h *testHandler) Named(name string) slog.Handler {
	h2 := *h
	if h.name != "" && name != "" {
		h2.name = h.name + "." + name
	} else if name != "" {
		h2.name = name
	}
	return &h2
}

// ResetNamed returns a handler with the name name in place of the current
// name. The logging package calls it for logging.ResetNamed.
func (h *testHandler) ResetNamed(name string) slog.Handler {
	h2 := *h
	h2.name = name
	return &h2
}

// levelLabel returns the level label of go-hclog, with the same width.
func levelLabel(level slog.Level) string {
	switch {
	case level < slog.LevelDebug:
		return "[TRACE]"
	case level < slog.LevelInfo:
		return "[DEBUG]"
	case level < slog.LevelWarn:
		return "[INFO] "
	case level < slog.LevelError:
		return "[WARN] "
	default:
		return "[ERROR]"
	}
}

// prefixedAttr is an attribute with the group prefix of its key.
type prefixedAttr struct {
	prefix string
	attr   slog.Attr
}

// writeAttr writes " key=value". A value with a space or a quote gets
// quotes. A group writes each of its attributes with the group prefix. The
// function uses a stack, not recursion (NASA P10 rule 1).
func writeAttr(b *strings.Builder, prefix string, a slog.Attr) {
	stack := []prefixedAttr{{prefix: prefix, attr: a}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		v := top.attr.Value.Resolve()
		if v.Kind() == slog.KindGroup {
			p := top.prefix
			if top.attr.Key != "" {
				p = top.prefix + top.attr.Key + "."
			}
			group := v.Group()
			// Push in reverse, so that the attributes go out in order.
			for k := len(group) - 1; k >= 0; k-- {
				stack = append(stack, prefixedAttr{prefix: p, attr: group[k]})
			}
			continue
		}
		if top.attr.Key == "" {
			continue
		}
		b.WriteString(" " + top.prefix + top.attr.Key + "=" + formatValue(v))
	}
}

// formatValue returns the text of v, with quotes when it has a space, a
// quote or an equals sign.
func formatValue(v slog.Value) string {
	var s string
	switch v.Kind() {
	case slog.KindTime:
		s = v.Time().Format(time.RFC3339Nano)
	case slog.KindAny:
		s = fmt.Sprintf("%v", v.Any())
	default:
		s = v.String()
	}
	if strings.ContainsAny(s, " \t\n\"=") {
		s = fmt.Sprintf("%q", s)
	}
	return s
}

var sendTestLogsToStdout = os.Getenv("NOLOGBUFFER") == "1"
var testLogOnlyFailed = os.Getenv("TEST_LOGGING_ONLY_FAILED") == "1"

// NewLogBuffer returns an io.Writer which buffers all writes. When the test
// ends, t.Failed is checked. If the test has failed or has been run in verbose
// mode all log output is printed to stdout.
//
// Set the env var NOLOGBUFFER=1 to disable buffering, resulting in all log
// output being written immediately to stdout.
//
// Typically log output is written either for failed tests or when go test
// is running with the verbose flag (-v) set. Setting TEST_LOGGING_ONLY_FAILED=1
// will prevent logs being output when the verbose flag is set if the test
// case is successful.
func NewLogBuffer(t TestingTB) io.Writer {
	if sendTestLogsToStdout {
		return os.Stdout
	}
	buf := &logBuffer{buf: new(bytes.Buffer)}
	t.Cleanup(func() {
		if t.Failed() || (!testLogOnlyFailed && testing.Verbose()) {
			buf.Lock()
			defer buf.Unlock()
			buf.buf.WriteTo(os.Stdout)
		}
	})
	return buf
}

type logBuffer struct {
	buf *bytes.Buffer
	sync.Mutex
}

func (lb *logBuffer) Write(p []byte) (n int, err error) {
	lb.Lock()
	defer lb.Unlock()
	return lb.buf.Write(p)
}
