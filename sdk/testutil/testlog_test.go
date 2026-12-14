// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"bytes"
	"context"
	"log/slog"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

var timePrefix = regexp.MustCompile(`(?m)^\S+ `)

func TestLoggerWithOutput_HclogFormat(t *testing.T) {
	var buf bytes.Buffer
	l := LoggerWithOutput(t, &buf)
	l.Log(context.Background(), LevelTrace, "trace line")
	l.With("peer", "a b").WithGroup("g").Info(`Using provider "aws"`, "k", 1, slog.Group("sub", "x", "y", "z", 2))
	l.Warn("no attributes")

	want := "[TRACE] TestLoggerWithOutput_HclogFormat: trace line\n" +
		"[INFO]  TestLoggerWithOutput_HclogFormat: Using provider \"aws\": peer=\"a b\" g.k=1 g.sub.x=y g.sub.z=2\n" +
		"[WARN]  TestLoggerWithOutput_HclogFormat: no attributes\n"
	require.Equal(t, want, timePrefix.ReplaceAllString(buf.String(), ""))
}

func TestTestHandler_Names(t *testing.T) {
	var buf bytes.Buffer
	h := LoggerWithOutput(t, &buf).Handler().(*testHandler)
	slog.New(h.Named("server").(*testHandler).Named("raft")).Info("named")
	slog.New(h.ResetNamed("connect.ca")).Info("reset")
	want := "[INFO]  TestTestHandler_Names.server.raft: named\n[INFO]  connect.ca: reset\n"
	require.Equal(t, want, timePrefix.ReplaceAllString(buf.String(), ""))
}

func TestParseLevel(t *testing.T) {
	for name, want := range map[string]slog.Level{"trace": LevelTrace, "DEBUG": slog.LevelDebug, " info ": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError} {
		got, ok := parseLevel(name)
		require.True(t, ok, name)
		require.Equal(t, want, got, name)
	}
	_, ok := parseLevel("loud")
	require.False(t, ok)
}
