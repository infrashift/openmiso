// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package logging makes the logger of the agent. The logger writes the text
// format or the JSON format to the standard output, to syslog and to a log
// file. It also sends the log lines to the monitor sinks.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"log/syslog"
	"path/filepath"
	"time"

	"github.com/hashicorp/go-hclog"
)

// Config is the log configuration of the agent.
type Config struct {
	// LogLevel is the minimum level of the log lines.
	LogLevel string

	// LogJSON selects the JSON format.
	LogJSON bool

	// Name is the name of the logger. Each log line starts with it.
	Name string

	// EnableSyslog also sends the log to syslog.
	EnableSyslog bool

	// SyslogFacility is the syslog facility.
	SyslogFacility string

	// LogFilePath is the path of the log file. If it is empty, the agent
	// writes no log file.
	LogFilePath string

	// LogRotateDuration is the time between two rotations of the log file.
	LogRotateDuration time.Duration

	// LogRotateBytes is the maximum number of bytes in a log file.
	LogRotateBytes int

	// LogRotateMaxFiles is the number of rotated log files to keep.
	LogRotateMaxFiles int
}

// defaultRotateDuration is the time between two rotations of the log file,
// if the configuration does not set it.
const defaultRotateDuration = 24 * time.Hour

// The agent tries to connect to syslog this number of times, with this delay
// between two tries.
const (
	syslogRetries = 12
	syslogDelay   = 5 * time.Second
)

// noErrorWriter writes to w and ignores the errors. A closed standard output
// must not stop the other log outputs.
type noErrorWriter struct {
	w io.Writer
}

// Write writes p to w. It always returns len(p) and no error.
//
// semscope: allow(NASA-P10-01) w.w is an io.Writer of another type, so the call is not recursion
func (w noErrorWriter) Write(p []byte) (int, error) {
	_, _ = w.w.Write(p) //nolint:errcheck // The error of one output must not stop the others. semscope: allow(NASA-P10-07) the error of one output must not stop the others.
	return len(p), nil
}

// Setup makes the logger of the agent from config. The logger writes to out,
// and also to syslog and to a log file if config sets them.
func Setup(config *Config, out io.Writer) (hclog.InterceptLogger, error) {
	if !ValidateLogLevel(config.LogLevel) {
		return nil, fmt.Errorf("invalid log level: %s. Valid log levels are: %v", config.LogLevel, allowedLogLevels())
	}

	writers := []io.Writer{noErrorWriter{w: out}}
	if config.EnableSyslog {
		w, err := newSyslogWriter(config.SyslogFacility)
		if err != nil {
			return nil, err
		}
		writers = append(writers, w)
	}
	if config.LogFilePath != "" {
		w, err := newLogFile(config)
		if err != nil {
			return nil, err
		}
		writers = append(writers, w)
	}

	level := new(slog.LevelVar)
	level.Set(SlogLevel(LevelFromString(config.LogLevel)))
	h := NewHandler(io.MultiWriter(writers...), &HandlerOptions{
		Level: level,
		JSON:  config.LogJSON,
		Name:  config.Name,
	})
	return NewHclogAdapter(h), nil
}

// newSyslogWriter connects to syslog with the facility name. A wrong name
// stops at once. A failed connection tries again after a delay.
func newSyslogWriter(name string) (io.Writer, error) {
	facility, err := syslogFacility(name)
	if err != nil {
		return nil, err
	}
	for range syslogRetries {
		w, dialErr := syslog.New(syslog.LOG_NOTICE|facility, "miso")
		if dialErr == nil {
			return &SyslogWrapper{l: stdSyslog{w: w}}, nil
		}
		time.Sleep(syslogDelay)
	}
	w, err := syslog.New(syslog.LOG_NOTICE|facility, "miso")
	if err != nil {
		timeout := time.Duration(syslogRetries) * syslogDelay
		return nil, fmt.Errorf("syslog setup did not succeed within timeout (%s): %w", timeout, err)
	}
	return &SyslogWrapper{l: stdSyslog{w: w}}, nil
}

// newLogFile opens the log file of config and removes the old rotated
// files.
func newLogFile(config *Config) (*LogFile, error) {
	dir, fileName := filepath.Split(config.LogFilePath)
	if fileName == "" {
		fileName = "miso.log"
	}
	duration := config.LogRotateDuration
	if duration == 0 {
		duration = defaultRotateDuration
	}
	logFile := &LogFile{
		fileName: fileName,
		logPath:  dir,
		duration: duration,
		maxBytes: config.LogRotateBytes,
		maxFiles: config.LogRotateMaxFiles,
	}
	if err := logFile.pruneFiles(); err != nil {
		return nil, fmt.Errorf("failed to prune log files: %w", err)
	}
	if err := logFile.openNew(); err != nil {
		return nil, fmt.Errorf("failed to setup logging: %w", err)
	}
	return logFile, nil
}
