// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"log/syslog"
	"testing"

	"github.com/stretchr/testify/require"
)

// testSyslogWriteLevelFunc is a levelWriter for the tests. It lets a test
// check the severity and the message that a SyslogWrapper writes.
type testSyslogWriteLevelFunc func(p syslog.Priority, m []byte) error

// WriteLevel is a wrapper for the identity to be called
func (f testSyslogWriteLevelFunc) WriteLevel(p syslog.Priority, m []byte) error {
	return f(p, m)
}

func TestSyslog_Wrapper(t *testing.T) {
	expectedMsg := []byte("test message")

	// generator for a writer that expects to be written with expectedPriority
	writerForPriority := func(expectedPriority syslog.Priority) testSyslogWriteLevelFunc {
		return func(p syslog.Priority, m []byte) error {
			require.Equal(t, expectedPriority, p)
			require.Equal(t, expectedMsg, m)
			return nil
		}
	}
	// [TRACE] is mapped to the LOG_DEBUG priority
	debugw := &SyslogWrapper{l: writerForPriority(syslog.LOG_DEBUG)}
	_, err := debugw.Write([]byte("[TRACE]   " + string(expectedMsg)))
	require.NoError(t, err)

	// [DEBUG] is mapped to the LOG_INFO priority
	infow := &SyslogWrapper{l: writerForPriority(syslog.LOG_INFO)}
	_, err = infow.Write([]byte("[DEBUG]     " + string(expectedMsg)))
	require.NoError(t, err)

	// [INFO] is mapped to the LOG_NOTICE priority
	noticew := &SyslogWrapper{l: writerForPriority(syslog.LOG_NOTICE)}
	_, err = noticew.Write([]byte("[INFO]     " + string(expectedMsg)))
	require.NoError(t, err)

	// [WARN] is mapped to the LOG_WARNING priority
	warnw := &SyslogWrapper{l: writerForPriority(syslog.LOG_WARNING)}
	_, err = warnw.Write([]byte("[WARN]     " + string(expectedMsg)))
	require.NoError(t, err)

	// [ERROR] is mapped to the LOG_ERR priority
	errorw := &SyslogWrapper{l: writerForPriority(syslog.LOG_ERR)}
	_, err = errorw.Write([]byte("[ERROR]        " + string(expectedMsg)))
	require.NoError(t, err)

	// [CRIT] is mapped to the LOG_CRIT priority
	critw := &SyslogWrapper{l: writerForPriority(syslog.LOG_CRIT)}
	_, err = critw.Write([]byte("[CRIT]  " + string(expectedMsg)))
	require.NoError(t, err)

	// unknown levels are written with LOG_NOTICE priority
	defaultw := &SyslogWrapper{l: writerForPriority(syslog.LOG_NOTICE)}
	_, err = defaultw.Write([]byte("[INVALID]     " + string(expectedMsg)))
	require.NoError(t, err)
}

func TestSyslog_Facility(t *testing.T) {
	cases := []struct {
		name string
		want syslog.Priority
	}{
		{"LOCAL0", syslog.LOG_LOCAL0},
		{"local7", syslog.LOG_LOCAL7},
		{"Local3", syslog.LOG_LOCAL3},
		{"DAEMON", syslog.LOG_DAEMON},
		{"authpriv", syslog.LOG_AUTHPRIV},
	}
	for _, tc := range cases {
		got, err := syslogFacility(tc.name)
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.want, got, tc.name)
	}

	for _, name := range []string{"", "LOCAL8", "LOCAL", "LOCAL00", "nosuch"} {
		_, err := syslogFacility(name)
		require.Error(t, err, name)
	}
}

func TestSyslog_WrapperLevelAtEnd(t *testing.T) {
	var gotPriority syslog.Priority
	var gotMsg []byte
	w := &SyslogWrapper{l: testSyslogWriteLevelFunc(func(p syslog.Priority, m []byte) error {
		gotPriority, gotMsg = p, m
		return nil
	})}

	n, err := w.Write([]byte("[ERROR]"))
	require.NoError(t, err)
	require.Equal(t, len("[ERROR]"), n)
	require.Equal(t, syslog.LOG_ERR, gotPriority)
	require.Empty(t, gotMsg)
}
