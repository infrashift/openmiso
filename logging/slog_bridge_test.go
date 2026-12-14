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
