// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"
)

// stripTime removes the time stamp at the start of each log line.
func stripTime(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "20") {
			_, rest, ok := strings.Cut(l, " ")
			require.True(t, ok, "line has no time stamp: %q", l)
			lines[i] = rest
		}
	}
	return strings.Join(lines, "\n")
}

// formatCase is one record for the format tests.
type formatCase struct {
	name  string
	level hclog.Level
	msg   string
	args  []interface{}
}

// formatCases are the records that the new handler and go-hclog must write
// the same.
func formatCases() []formatCase {
	return []formatCase{
		{"plain", hclog.Info, "agent started", nil},
		{"debug", hclog.Debug, "debug line", []interface{}{"a", 1}},
		{"trace", hclog.Trace, "trace line", nil},
		{"warn", hclog.Warn, "warn line", []interface{}{"key", "value"}},
		{"error", hclog.Error, "failed", []interface{}{"error", errors.New("the disk is full")}},
		{"quoted", hclog.Info, "quoted", []interface{}{"path", "/a b/c", "empty", ""}},
		{"multiline", hclog.Info, "multi", []interface{}{"text", "line one\nline two"}},
		{"numbers", hclog.Info, "numbers", []interface{}{"i", 42, "u", uint64(7), "neg", int64(-3)}},
		{"bool and duration", hclog.Info, "other", []interface{}{"ok", true, "took", 1500 * time.Millisecond}},
		{"odd args", hclog.Info, "odd", []interface{}{"a", 1, "lost"}},
		{"no message", hclog.Info, "", []interface{}{"a", 1}},
		{"string slice", hclog.Info, "slice", []interface{}{"names", []string{"a", "b c"}}},
		{"int slice", hclog.Info, "slice", []interface{}{"ports", []int{80, 443}}},
		{"fmt", hclog.Info, "fmt", []interface{}{"servers", hclog.Fmt("%+v", []string{"s1", "s2"})}},
		{"hex", hclog.Info, "hex", []interface{}{"flags", hclog.Hex(255)}},
		{"octal and binary", hclog.Info, "oct", []interface{}{"mode", hclog.Octal(0o644), "bits", hclog.Binary(5)}},
	}
}

// newHclogPair returns a go-hclog logger and an adapter. Both write to their
// own buffer, at the trace level, with the name "agent.server".
func newHclogPair(asJSON bool) (ref hclog.Logger, want *bytes.Buffer, a hclog.Logger, got *bytes.Buffer) {
	want, got = new(bytes.Buffer), new(bytes.Buffer)
	ref = hclog.New(&hclog.LoggerOptions{
		Name:       "agent",
		Level:      hclog.Trace,
		Output:     want,
		JSONFormat: asJSON,
	}).Named("server")
	level := new(slog.LevelVar)
	level.Set(LevelTrace)
	a = NewHclogAdapter(NewHandler(got, &HandlerOptions{Level: level, JSON: asJSON, Name: "agent"})).Named("server")
	return ref, want, a, got
}

func TestHandler_TextFormatMatchesHclog(t *testing.T) {
	for _, tc := range formatCases() {
		t.Run(tc.name, func(t *testing.T) {
			ref, want, a, got := newHclogPair(false)
			ref.Log(tc.level, tc.msg, tc.args...)
			a.Log(tc.level, tc.msg, tc.args...)
			require.Equal(t, stripTime(t, want.String()), stripTime(t, got.String()))
		})
	}
}

func TestHandler_JSONFormatMatchesHclog(t *testing.T) {
	for _, tc := range formatCases() {
		t.Run(tc.name, func(t *testing.T) {
			ref, want, a, got := newHclogPair(true)
			ref.Log(tc.level, tc.msg, tc.args...)
			a.Log(tc.level, tc.msg, tc.args...)

			var w, g map[string]any
			require.NoError(t, json.Unmarshal(want.Bytes(), &w))
			require.NoError(t, json.Unmarshal(got.Bytes(), &g))
			ts, ok := g["@timestamp"].(string)
			require.True(t, ok)
			_, err := time.Parse(timeFormatJSON, ts)
			require.NoError(t, err)
			delete(w, "@timestamp")
			delete(g, "@timestamp")
			require.Equal(t, w, g)
		})
	}
}

func TestHandler_TextTimeFormat(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, nil))
	l.Info("hello")
	ts, _, ok := strings.Cut(buf.String(), " ")
	require.True(t, ok)
	_, err := time.Parse(timeFormatText, ts)
	require.NoError(t, err)
}

func TestHandler_SlogAttrsAndGroups(t *testing.T) {
	var buf bytes.Buffer
	h := NewHandler(&buf, &HandlerOptions{Name: "agent"})
	l := slog.New(h.Named("dns")).With("node", "n1").WithGroup("req")
	l.Info("query", "name", "web.service.miso", slog.Group("peer", "addr", "10.0.0.1"))
	require.Equal(t,
		"[INFO]  agent.dns: query: node=n1 req.name=web.service.miso req.peer.addr=10.0.0.1\n",
		stripTime(t, buf.String()))
}

func TestHandler_GroupRules(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, nil))
	l.Info("groups",
		slog.Group("", "inline", 1),
		slog.Group("empty"),
		slog.Attr{},
		slog.Group("a", slog.Group("b", "c", 2)))
	require.Equal(t, "[INFO]  groups: inline=1 a.b.c=2\n", stripTime(t, buf.String()))
}

func TestHandler_DeepGroupStops(t *testing.T) {
	attr := slog.Int("x", 1)
	for range maxGroupDepth + 2 {
		attr = slog.Group("g", attr)
	}
	flat := flattenAttrs([]slog.Attr{attr})
	require.Len(t, flat, 1)
	require.Equal(t, strings.Repeat("g.", maxGroupDepth-1)+"g", flat[0].key)
}

func TestHandler_LevelChangeHasEffectOnAllLoggers(t *testing.T) {
	var buf bytes.Buffer
	a := NewHclogAdapter(NewHandler(&buf, nil))
	child := a.Named("child")

	child.Debug("hidden")
	require.Empty(t, buf.String())

	a.SetLevel(hclog.Debug)
	require.Equal(t, hclog.Debug, child.GetLevel())
	require.True(t, child.IsDebug())
	require.False(t, child.IsTrace())
	child.Debug("shown")
	require.Equal(t, "[DEBUG] child: shown\n", stripTime(t, buf.String()))

	buf.Reset()
	a.SetLevel(hclog.Off)
	child.Error("hidden")
	require.Empty(t, buf.String())
	require.Equal(t, hclog.Off, a.GetLevel())
}

// recordSink keeps the entries that it receives.
type recordSink struct {
	mu      sync.Mutex
	entries []string
}

func (s *recordSink) Accept(name string, level hclog.Level, msg string, args ...interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, level.String()+" "+name+" "+msg)
	_ = args
}

func (s *recordSink) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.entries...)
}

func TestHandler_SinkGetsEachLevel(t *testing.T) {
	var buf bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelError)
	a := NewHclogAdapter(NewHandler(&buf, &HandlerOptions{Level: level, Name: "agent"}))
	sink := &recordSink{}
	a.RegisterSink(sink)
	a.RegisterSink(sink)

	named := a.NamedIntercept("server")
	named.Trace("t")
	named.Debug("d")
	named.Info("i")
	named.Warn("w")
	named.Error("e")

	require.Equal(t, []string{
		"trace agent.server t",
		"debug agent.server d",
		"info agent.server i",
		"warn agent.server w",
		"error agent.server e",
	}, sink.got())
	require.Equal(t, "[ERROR] agent.server: e\n", stripTime(t, buf.String()))

	// Another logger of the handler can remove the sink.
	named.DeregisterSink(sink)
	a.Info("after")
	require.Len(t, sink.got(), 5)
}

func TestHandler_StandardLoggerInfersLevels(t *testing.T) {
	var buf bytes.Buffer
	a := NewHclogAdapter(NewHandler(&buf, &HandlerOptions{Name: "serf"}))
	std := a.StandardLogger(&hclog.StandardLoggerOptions{InferLevels: true})
	std.Print("[WARN] memberlist: suspect node")
	std.Print("[DEBUG] hidden")
	std.Print("[ERR] failed")
	std.Print("no level")
	require.Equal(t,
		"[WARN]  serf: memberlist: suspect node\n[ERROR] serf: failed\n[INFO]  serf: no level\n",
		stripTime(t, buf.String()))
}

func TestHandler_StandardLoggerForceLevel(t *testing.T) {
	var buf bytes.Buffer
	a := NewHclogAdapter(NewHandler(&buf, nil))
	std := a.StandardLogger(&hclog.StandardLoggerOptions{ForceLevel: hclog.Error})
	std.Print("[INFO] text")
	require.Equal(t, "[ERROR] [INFO] text\n", stripTime(t, buf.String()))
}

func TestHandler_WithAddsImpliedArgs(t *testing.T) {
	var buf bytes.Buffer
	a := NewHclogAdapter(NewHandler(&buf, nil))
	w := a.With("node", "n1")
	require.Equal(t, []interface{}{"node", "n1"}, w.ImpliedArgs())
	w.Info("up", "port", 8500)
	require.Equal(t, "[INFO]  up: node=n1 port=8500\n", stripTime(t, buf.String()))
}

func TestHandler_LevelsMapBothWays(t *testing.T) {
	for _, l := range []hclog.Level{hclog.Trace, hclog.Debug, hclog.Info, hclog.Warn, hclog.Error, hclog.Off} {
		require.Equal(t, l, HclogLevel(SlogLevel(l)), l.String())
	}
	require.Equal(t, slog.LevelInfo, SlogLevel(hclog.NoLevel))
}
