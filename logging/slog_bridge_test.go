// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"
)

func TestToSlog_HclogLogger(t *testing.T) {
	var buf bytes.Buffer
	hl := hclog.New(&hclog.LoggerOptions{Name: "test", Level: hclog.Info, Output: &buf})
	l := Named(ToSlog(hl), "fsm").With("node", "n1").WithGroup("req")

	require.False(t, l.Enabled(context.Background(), slog.LevelDebug))
	require.True(t, l.Enabled(context.Background(), slog.LevelInfo))

	l.Debug("hidden")
	l.Warn("applied", "index", 7)
	require.Equal(t, "[WARN]  test.fsm: applied: node=n1 req.index=7\n", stripTime(t, buf.String()))
}

func TestToSlog_AdapterUsesHandler(t *testing.T) {
	var buf bytes.Buffer
	a := NewHclogAdapter(NewHandler(&buf, &HandlerOptions{Name: "agent"}))
	l := ToSlog(a.Named("server"))
	_, ok := l.Handler().(*Handler)
	require.True(t, ok)

	Named(l, "fsm").Info("snapshot created")
	require.Equal(t, "[INFO]  agent.server.fsm: snapshot created\n", stripTime(t, buf.String()))
}

func TestNamed_OtherHandler(t *testing.T) {
	var buf bytes.Buffer
	l := Named(slog.New(slog.NewTextHandler(&buf, nil)), "fsm")
	l.Info("x")
	require.Contains(t, buf.String(), "@module=fsm")
}

func TestNewDiscard(t *testing.T) {
	l := NewDiscard()
	require.False(t, l.Enabled(context.Background(), slog.LevelError))
	l.Error("nothing")
}

func TestToHclog_HandlerLogger(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, &HandlerOptions{Name: "agent"}))
	hl := ToHclog(l)
	_, ok := hl.(*HclogAdapter)
	require.True(t, ok)

	hl.Named("aws").Info("login", "role", "r1")
	require.Equal(t, "[INFO]  agent.aws: login: role=r1\n", stripTime(t, buf.String()))
}

func TestToHclog_GivesBackTheHclogLogger(t *testing.T) {
	hl := hclog.NewNullLogger()
	require.Same(t, hl, ToHclog(ToSlog(hl)))
}

func TestToHclog_OtherHandler(t *testing.T) {
	var buf bytes.Buffer
	hl := ToHclog(slog.New(slog.NewTextHandler(&buf, nil)))
	hl.Warn("refresh failed", "error", "timeout")
	require.Contains(t, buf.String(), "level=INFO")
	require.Contains(t, buf.String(), "refresh failed: error=timeout")
}

func TestNewStdLogger_InfersLevels(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, &HandlerOptions{Name: "auto_config"}))
	std := NewStdLogger(l)
	std.Print("[DEBUG] discover-aws: hidden")
	std.Print("[WARN] discover-aws: no instances")
	std.Print("plain line")
	require.Equal(t, "[WARN]  auto_config: discover-aws: no instances\n[INFO]  auto_config: plain line\n", stripTime(t, buf.String()))
}

func TestResetNamed_ReplacesTheName(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, &HandlerOptions{Name: "agent.server"}))
	ResetNamed(l, "connect.ca").Info("hello")
	require.Equal(t, "[INFO]  connect.ca: hello\n", stripTime(t, buf.String()))
}

func TestSetLevel_ChangesTheSharedLevel(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewHandler(&buf, &HandlerOptions{Name: "agent"}))
	named := Named(l, "dns")
	require.True(t, SetLevel(l, slog.LevelDebug))
	named.Debug("visible")
	require.True(t, SetLevel(l, slog.LevelError))
	named.Warn("hidden")
	require.Equal(t, "[DEBUG] agent.dns: visible\n", stripTime(t, buf.String()))
}

func TestSetLevel_OtherHandler(t *testing.T) {
	l := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	require.False(t, SetLevel(l, slog.LevelDebug))
}

// fakeNamer is a handler with a name of its own, as the test handler of
// sdk/testutil has.
type fakeNamer struct {
	slog.Handler
	name string
}

func (f *fakeNamer) Named(name string) slog.Handler {
	return &fakeNamer{Handler: f.Handler, name: f.name + "." + name}
}

func (f *fakeNamer) ResetNamed(name string) slog.Handler {
	return &fakeNamer{Handler: f.Handler, name: name}
}

func TestNamed_AsksTheHandlerForTheName(t *testing.T) {
	l := slog.New(&fakeNamer{Handler: slog.NewTextHandler(&bytes.Buffer{}, nil), name: "test"})
	named, ok := Named(l, "server").Handler().(*fakeNamer)
	require.True(t, ok)
	require.Equal(t, "test.server", named.name)
	reset, ok := ResetNamed(l, "connect.ca").Handler().(*fakeNamer)
	require.True(t, ok)
	require.Equal(t, "connect.ca", reset.name)
}
