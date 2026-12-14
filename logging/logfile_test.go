// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestLogFile_Rotation_MaxDuration(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	tempDir := testutil.TempDir(t, "")
	logFile := LogFile{
		fileName: "miso.log",
		logPath:  tempDir,
		duration: 50 * time.Millisecond,
	}

	mustWrite(t, &logFile, "Hello World")
	time.Sleep(3 * logFile.duration)
	mustWrite(t, &logFile, "Second File")
	require.Len(t, listDir(t, tempDir), 2)
}

func TestLogFile_openNew(t *testing.T) {
	logFile := LogFile{
		fileName: "miso.log",
		logPath:  testutil.TempDir(t, ""),
		duration: defaultRotateDuration,
	}
	err := logFile.openNew()
	require.NoError(t, err)

	msg := "[INFO] Something"
	_, err = logFile.Write([]byte(msg))
	require.NoError(t, err)

	content, err := os.ReadFile(logFile.file.Name())
	require.NoError(t, err)
	require.Contains(t, string(content), msg)
}

func TestLogFile_renameCurrentFile(t *testing.T) {
	logFile := LogFile{
		fileName: "miso.log",
		logPath:  testutil.TempDir(t, ""),
		duration: defaultRotateDuration,
	}
	err := logFile.openNew()
	require.NoError(t, err)

	err = logFile.renameCurrentFile()
	require.NoError(t, err)

	_, err = os.ReadFile(logFile.file.Name())
	require.Contains(t, err.Error(), "no such file or directory")
}

func TestLogFile_Rotation_MaxBytes(t *testing.T) {
	tempDir := testutil.TempDir(t, "LogWriterBytes")
	logFile := LogFile{
		fileName: "somefile.log",
		logPath:  tempDir,
		maxBytes: 10,
		duration: defaultRotateDuration,
	}
	mustWrite(t, &logFile, "Hello World")
	mustWrite(t, &logFile, "Second File")
	require.Len(t, listDir(t, tempDir), 2)
}

func TestLogFile_PruneFiles(t *testing.T) {
	tempDir := testutil.TempDir(t, t.Name())
	logFile := LogFile{
		fileName: "miso.log",
		logPath:  tempDir,
		maxBytes: 10,
		duration: defaultRotateDuration,
		maxFiles: 1,
	}
	mustWrite(t, &logFile, "[INFO] Hello World")
	mustWrite(t, &logFile, "[INFO] Second File")
	mustWrite(t, &logFile, "[INFO] Third File")

	logFiles := listDir(t, tempDir)
	sort.Strings(logFiles)
	require.Len(t, logFiles, 2)

	content, err := os.ReadFile(filepath.Join(tempDir, logFiles[0])) //nolint:gosec // G304: the test reads its own temporary file.
	require.NoError(t, err)
	require.Contains(t, string(content), "Second File")

	content, err = os.ReadFile(filepath.Join(tempDir, logFiles[1])) //nolint:gosec // G304: the test reads its own temporary file.
	require.NoError(t, err)
	require.Contains(t, string(content), "Third File")
}

func TestLogFile_PruneFiles_Disabled(t *testing.T) {
	tempDir := testutil.TempDir(t, t.Name())
	logFile := LogFile{
		fileName: "somename.log",
		logPath:  tempDir,
		maxBytes: 10,
		duration: defaultRotateDuration,
		maxFiles: 0,
	}
	mustWrite(t, &logFile, "[INFO] Hello World")
	mustWrite(t, &logFile, "[INFO] Second File")
	mustWrite(t, &logFile, "[INFO] Third File")
	require.Len(t, listDir(t, tempDir), 3)
}

func TestLogFile_FileRotation_Disabled(t *testing.T) {
	tempDir := testutil.TempDir(t, t.Name())
	logFile := LogFile{
		fileName: "miso.log",
		logPath:  tempDir,
		maxBytes: 10,
		maxFiles: -1,
	}
	mustWrite(t, &logFile, "[INFO] Hello World")
	mustWrite(t, &logFile, "[INFO] Second File")
	mustWrite(t, &logFile, "[INFO] Third File")
	require.Len(t, listDir(t, tempDir), 1)
}

// mustWrite writes line to l and stops the test on an error.
func mustWrite(t *testing.T, l *LogFile, line string) {
	t.Helper()
	_, err := l.Write([]byte(line))
	require.NoError(t, err)
}

func listDir(t *testing.T, name string) []string {
	t.Helper()
	fh, err := os.Open(name) //nolint:gosec // G304: the test reads its own temporary directory.
	require.NoError(t, err)
	files, err := fh.Readdirnames(100)
	require.NoError(t, err)
	return files
}

// TestLogFile_PruneErrorKeepsLogging checks that the log file continues
// when the rotation cannot remove an old file. Before the fix, the rotation
// left the file closed, and all later writes failed.
func TestLogFile_PruneErrorKeepsLogging(t *testing.T) {
	tempDir := testutil.TempDir(t, t.Name())
	// A directory that is not empty has the name of a rotated file, so the
	// rotation cannot remove it.
	blocker := filepath.Join(tempDir, "miso-0001.log")
	require.NoError(t, os.Mkdir(blocker, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(blocker, "keep"), nil, 0o600))

	logFile := LogFile{
		fileName: "miso.log",
		logPath:  tempDir,
		maxBytes: 10,
		duration: defaultRotateDuration,
		maxFiles: 1,
	}
	_, err := logFile.Write([]byte("[INFO] Hello World"))
	require.NoError(t, err)

	n, err := logFile.Write([]byte("[INFO] Second File"))
	require.Error(t, err)
	require.Equal(t, len("[INFO] Second File"), n)

	_, err = logFile.Write([]byte("[INFO] Third File"))
	require.Error(t, err)

	content, err := os.ReadFile(filepath.Join(tempDir, "miso.log")) //nolint:gosec // G304: the test reads its own temporary file.
	require.NoError(t, err)
	require.Contains(t, string(content), "Third File")
}
