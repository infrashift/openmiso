// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"bytes"
	"fmt"
	"log/syslog"
	"strings"
)

// levelWriter writes one message with a syslog severity.
type levelWriter interface {
	WriteLevel(p syslog.Priority, m []byte) error
}

// stdSyslog writes to the system log with the log/syslog package.
type stdSyslog struct {
	w *syslog.Writer
}

// WriteLevel writes m with the severity p. An unknown severity writes with the
// notice severity.
func (s stdSyslog) WriteLevel(p syslog.Priority, m []byte) error {
	msg := string(m)
	switch p {
	case syslog.LOG_DEBUG:
		return s.w.Debug(msg)
	case syslog.LOG_INFO:
		return s.w.Info(msg)
	case syslog.LOG_WARNING:
		return s.w.Warning(msg)
	case syslog.LOG_ERR:
		return s.w.Err(msg)
	case syslog.LOG_CRIT:
		return s.w.Crit(msg)
	default:
		return s.w.Notice(msg)
	}
}

// syslogFacility gives the syslog facility for a name, for example LOCAL0.
// The name is not case-sensitive.
func syslogFacility(name string) (syslog.Priority, error) {
	switch strings.ToUpper(name) {
	case "KERN":
		return syslog.LOG_KERN, nil
	case "USER":
		return syslog.LOG_USER, nil
	case "MAIL":
		return syslog.LOG_MAIL, nil
	case "DAEMON":
		return syslog.LOG_DAEMON, nil
	case "AUTH":
		return syslog.LOG_AUTH, nil
	case "SYSLOG":
		return syslog.LOG_SYSLOG, nil
	case "LPR":
		return syslog.LOG_LPR, nil
	case "NEWS":
		return syslog.LOG_NEWS, nil
	case "UUCP":
		return syslog.LOG_UUCP, nil
	case "CRON":
		return syslog.LOG_CRON, nil
	case "AUTHPRIV":
		return syslog.LOG_AUTHPRIV, nil
	case "FTP":
		return syslog.LOG_FTP, nil
	}
	return localFacility(name)
}

// localFacility gives the facility for the names LOCAL0 to LOCAL7.
func localFacility(name string) (syslog.Priority, error) {
	upper := strings.ToUpper(name)
	if len(upper) == len("LOCAL0") && strings.HasPrefix(upper, "LOCAL") {
		n := upper[len(upper)-1]
		if n >= '0' && n <= '7' {
			step := syslog.LOG_LOCAL1 - syslog.LOG_LOCAL0
			return syslog.LOG_LOCAL0 + syslog.Priority(n-'0')*step, nil
		}
	}
	return 0, fmt.Errorf("unknown syslog facility %q", name)
}

// The level names that a log line holds in square brackets.
const (
	levelTrace = "TRACE"
	levelDebug = "DEBUG"
	levelWarn  = "WARN"
	levelError = "ERROR"
	levelCrit  = "CRIT"
)

// levelPriority gives the syslog severity for a log level.
func levelPriority(level string) syslog.Priority {
	switch level {
	case levelTrace:
		return syslog.LOG_DEBUG
	case levelDebug:
		return syslog.LOG_INFO
	case levelWarn:
		return syslog.LOG_WARNING
	case levelError:
		return syslog.LOG_ERR
	case levelCrit:
		return syslog.LOG_CRIT
	default:
		return syslog.LOG_NOTICE
	}
}

// SyslogWrapper removes the level from each log line and writes the line to
// syslog with the severity of the level. It implements io.Writer.
type SyslogWrapper struct {
	l levelWriter
}

// Write writes one log line to syslog.
func (s *SyslogWrapper) Write(p []byte) (int, error) {
	var level string
	afterLevel := p
	x := bytes.IndexByte(p, '[')
	if x >= 0 {
		y := bytes.IndexByte(p[x:], ']')
		if y >= 0 {
			level = string(p[x+1 : x+y])
			afterLevel = bytes.TrimLeft(p[x+y+1:], " ")
		}
	}

	err := s.l.WriteLevel(levelPriority(level), afterLevel)
	return len(p), err
}
