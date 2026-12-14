// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"log/slog"
	"os"
	"sync"

	"github.com/infrashift/openmiso/logging"
)

// startupLogger is a shim. It lets the signal handler (and other code) write
// log lines to the correct output during the startup phases. At first, the
// logging configuration is not ready. So, the shim writes the caught signals
// to the UI output. A signal can stop the startup before the agent starts.
// Later, agent.Start can block while it gets auto TLS or auto-config data from
// the servers. Then the logging configuration is ready, and the shim writes
// the signals to the real logger.
type startupLogger struct {
	mu     sync.Mutex
	logger *slog.Logger
}

func newStartupLogger() *startupLogger {
	return &startupLogger{
		// At this time, the logging configuration is not parsed. Use the
		// defaults to show at least some output to the user.
		logger: slog.New(logging.NewHandler(os.Stderr, &logging.HandlerOptions{
			Name: "agent.startup",
			// Until the logging configuration is ready, no UI line has a time
			// prefix. So, use the prefix of the "Info" lines. This prefix has one
			// space less than PrefixedUI, because the handler adds a space after
			// the time prefix.
			TimeFormat: "   ",
		})),
	}
}

// SetLogger replaces the logger of the shim.
func (l *startupLogger) SetLogger(logger *slog.Logger) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger = logger
}

// Info writes an info log line.
func (l *startupLogger) Info(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger.Info(msg, args...)
}

// Warn writes a warning log line.
func (l *startupLogger) Warn(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger.Warn(msg, args...)
}

// Error writes an error log line.
func (l *startupLogger) Error(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.logger.Error(msg, args...)
}
