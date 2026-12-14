// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package monitor

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/logging"
)

// newLogger returns a logger at the level level and its handler. The
// handler writes to io.Discard.
func newLogger(level slog.Level) (*slog.Logger, *logging.Handler) {
	lv := new(slog.LevelVar)
	lv.Set(level)
	h := logging.NewHandler(io.Discard, &logging.HandlerOptions{Level: lv})
	return slog.New(h), h
}

// receive returns the next line of logCh, or stops the test after three
// seconds.
func receive(t *testing.T, logCh <-chan []byte) string {
	t.Helper()
	select {
	case line := <-logCh:
		return string(line)
	case <-time.After(3 * time.Second):
		t.Fatal("expected to receive from log channel")
		return ""
	}
}

func TestMonitor_Start(t *testing.T) {
	logger, h := newLogger(slog.LevelError)
	m := New(Config{BufferSize: 512, Handler: h, Level: slog.LevelDebug})
	logCh := m.Start()
	t.Cleanup(func() { m.Stop() })

	logger.Debug("test log")
	require.Contains(t, receive(t, logCh), "[DEBUG] test log")
}

// TestMonitor_EachLevel checks that a monitor gets the lines at its level
// and above, and no line below its level. The level of the handler has no
// effect.
func TestMonitor_EachLevel(t *testing.T) {
	levels := []struct {
		level slog.Level
		tag   string
	}{
		{logging.LevelTrace, "[TRACE]"},
		{slog.LevelDebug, "[DEBUG]"},
		{slog.LevelInfo, "[INFO] "},
		{slog.LevelWarn, "[WARN] "},
		{slog.LevelError, "[ERROR]"},
	}
	for i, mon := range levels {
		t.Run(mon.tag, func(t *testing.T) {
			logger, h := newLogger(logging.LevelOff)
			m, ok := New(Config{BufferSize: 16, Handler: h, Level: mon.level}).(*monitor)
			require.True(t, ok)
			logCh := m.Start()

			for _, l := range levels {
				logger.Log(t.Context(), l.level, "line")
			}
			// Receive puts each line in logCh before Log returns. Wait until
			// the send loop moves all the lines, because Stop ends the loop.
			want := len(levels) - i
			require.Eventually(t, func() bool {
				return len(m.logCh) == 0 && len(logCh) == want
			}, 3*time.Second, 10*time.Millisecond)
			require.Zero(t, m.Stop())

			var got []string
			for line := range logCh {
				got = append(got, string(line))
			}
			require.Len(t, got, want)
			for j, line := range got {
				require.Contains(t, line, levels[i+j].tag+" line")
			}
		})
	}
}

func TestMonitor_JSON(t *testing.T) {
	logger, h := newLogger(slog.LevelError)
	m := New(Config{Handler: h, Level: slog.LevelInfo, JSON: true})
	logCh := m.Start()
	t.Cleanup(func() { m.Stop() })

	logger.Info("test log", "key", "value")
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(receive(t, logCh)), &got))
	require.Equal(t, "info", got["@level"])
	require.Equal(t, "test log", got["@message"])
	require.Equal(t, "value", got["key"])
}

func TestMonitor_Stop(t *testing.T) {
	logger, h := newLogger(slog.LevelError)
	m := New(Config{BufferSize: 512, Handler: h, Level: slog.LevelDebug})
	logCh := m.Start()
	logger.Debug("test log")

	require.Eventually(t, func() bool {
		return len(logCh) == 1
	}, 3*time.Second, 10*time.Millisecond, "expected logCh to have 1 log in it")

	m.Stop()
	m.Stop()

	// The monitor does not send this line.
	logger.Debug("After Stop")

	for line := range logCh {
		require.Contains(t, string(line), "[DEBUG] test log")
	}
}

func TestMonitor_DroppedMessages(t *testing.T) {
	logger, h := newLogger(slog.LevelWarn)
	cfg := Config{BufferSize: 5, Handler: h, Level: slog.LevelDebug}
	m := New(cfg)
	logCh := m.Start()

	// Send more lines than the two buffers keep: the internal channel, the
	// channel of Start and one line more.
	for i := 0; i <= 2*cfg.BufferSize+1; i++ {
		logger.Debug(fmt.Sprintf("test message %d", i))
	}

	require.Eventually(t, func() bool {
		return len(logCh) == cfg.BufferSize
	}, 3*time.Second, 10*time.Millisecond, "expected logCh to have a full log buffer")

	// The number of dropped lines depends on the scheduler.
	require.GreaterOrEqual(t, m.Stop(), 1)
}

func TestMonitor_ZeroBufSizeDefault(t *testing.T) {
	logger, h := newLogger(slog.LevelError)
	m := New(Config{BufferSize: 0, Handler: h, Level: slog.LevelDebug})
	logCh := m.Start()
	t.Cleanup(func() { m.Stop() })

	logger.Debug("test log")
	require.Equal(t, defaultBufferSize, cap(logCh))
	require.Contains(t, receive(t, logCh), "[DEBUG] test log")
}

func TestMonitor_SendAfterStop(t *testing.T) {
	_, h := newLogger(slog.LevelError)
	m, ok := New(Config{Handler: h}).(*monitor)
	require.True(t, ok)

	m.Stop()
	require.ErrorIs(t, m.send([]byte("write after close")), errStopped)
	require.EqualError(t, errStopped, "monitor stopped")
}
