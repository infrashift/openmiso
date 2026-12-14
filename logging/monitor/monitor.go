// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package monitor sends the log lines of the agent to a client. The level of
// the monitor can be different from the level of the agent log.
package monitor

import (
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// defaultBufferSize is the number of lines that the monitor keeps when the
// client reads too slowly.
const defaultBufferSize = 512

// errStopped is the error of a line that arrives after Stop.
var errStopped = errors.New("monitor stopped") // semscope: allow(NASA-P10-06) a sentinel error.

// Monitor sends the log lines of a logging.Handler to a channel.
type Monitor interface {
	// Start registers the monitor on the handler. It returns a channel that
	// gets each log line at the level of the monitor or above.
	Start() <-chan []byte

	// Stop removes the monitor from the handler and closes the channel. It
	// returns the number of lines that the monitor dropped, because the
	// channel was full.
	Stop() int
}

// Config is the configuration of a monitor.
type Config struct {
	// BufferSize is the number of lines that the monitor keeps. Zero gives
	// 512.
	BufferSize int

	// Handler is the handler that the monitor reads.
	Handler *logging.Handler

	// Level is the minimum level of the lines that the monitor sends. It does
	// not depend on the level of the handler.
	Level slog.Level

	// JSON selects the JSON format of the lines.
	JSON bool
}

// monitor is a logging.Sink that sends the log lines to a channel.
type monitor struct {
	handler *logging.Handler
	level   slog.Level
	json    bool

	// logCh keeps the lines until the send loop reads them.
	logCh chan []byte

	// dropped is the number of lines that the monitor dropped.
	dropped atomic.Int64

	// doneCh closes when the monitor stops.
	doneCh   chan struct{}
	stopOnce sync.Once

	bufSize int
}

// New returns a monitor. Call Start to start it.
func New(cfg Config) Monitor {
	assert.That(cfg.Handler != nil, "monitor.New: the handler cannot be nil")
	assert.That(cfg.BufferSize >= 0, "monitor.New: the buffer size cannot be negative")
	bufSize := cfg.BufferSize
	if bufSize == 0 {
		bufSize = defaultBufferSize
	}
	return &monitor{
		handler: cfg.Handler,
		level:   cfg.Level,
		json:    cfg.JSON,
		logCh:   make(chan []byte, bufSize),
		doneCh:  make(chan struct{}),
		bufSize: bufSize,
	}
}

// Stop removes the monitor from the handler and stops the send loop. A
// second call does nothing more.
func (m *monitor) Stop() int {
	m.stopOnce.Do(func() {
		m.handler.DeregisterSink(m)
		close(m.doneCh)
	})
	return int(m.dropped.Load())
}

// Start starts the send loop and registers the monitor on the handler.
func (m *monitor) Start() <-chan []byte {
	streamCh := make(chan []byte, m.bufSize)
	started := make(chan struct{})
	go m.sendLoop(streamCh, started)

	// Wait for the send loop before the first line arrives.
	<-started
	m.handler.RegisterSink(m)
	return streamCh
}

// sendLoop moves the lines from logCh to streamCh until the monitor stops.
func (m *monitor) sendLoop(streamCh chan<- []byte, started chan<- struct{}) {
	defer close(streamCh)
	close(started)
	// semscope: allow(NASA-P10-02) the loop runs until the monitor stops
	for {
		select {
		case line := <-m.logCh:
			select {
			case <-m.doneCh:
				return
			case streamCh <- line:
			}
		case <-m.doneCh:
			return
		}
	}
}

// Receive formats e and sends the line, if the level of e is at the level of
// the monitor or above. It implements logging.Sink.
func (m *monitor) Receive(e *logging.Entry) {
	if e.Level < m.level {
		return
	}
	_ = m.send(logging.Format(e, m.json)) //nolint:errcheck // A line after Stop has no place to go. semscope: allow(NASA-P10-07) a line after Stop has no place to go.
}

// send puts line in logCh. It drops the line if logCh is full, and returns
// an error after Stop.
func (m *monitor) send(line []byte) error {
	select {
	case <-m.doneCh:
		return errStopped
	default:
	}

	select {
	case m.logCh <- line:
	default:
		m.dropped.Add(1)
	}
	return nil
}
