// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// logFileMode is the mode of a new log file. The group can read the file,
// so that a log reader in the group can collect it.
const logFileMode os.FileMode = 0o640

// LogFile is an io.Writer that writes to a log file and rotates the file.
// It rotates the file after a time or after a number of bytes. It keeps a
// number of rotated files.
type LogFile struct {
	// fileName is the name of the log file.
	fileName string

	// logPath is the directory of the log file.
	logPath string

	// duration is the time between two rotations.
	duration time.Duration

	// lastCreated is the time when the current file started.
	lastCreated time.Time

	// file is the current file.
	file *os.File

	// maxBytes is the maximum number of bytes in a file. Zero or less gives
	// no limit.
	maxBytes int

	// bytesWritten is the number of bytes in the current file.
	bytesWritten int64

	// maxFiles is the number of rotated files to keep. Zero keeps all the
	// files. A negative value keeps no rotated file.
	maxFiles int

	// mode is the exact mode of each file. Zero uses logFileMode and the
	// umask.
	mode os.FileMode

	// closed is true after Close. Then a write does not open the file again.
	closed bool

	// mu serializes the writes and the rotations.
	mu sync.Mutex
}

// fileNamePattern returns the name of a rotated file, with "%s" for the
// time of the rotation. A name with no extension gets the extension ".log".
func (l *LogFile) fileNamePattern() string {
	fileExt := filepath.Ext(l.fileName)
	if fileExt == "" {
		fileExt = ".log"
	}
	return strings.TrimSuffix(l.fileName, fileExt) + "-%s" + fileExt
}

// openNew opens the log file. The file always has the same name, so the
// writes append to it and do not delete old log data.
func (l *LogFile) openNew() error {
	path := filepath.Join(l.logPath, l.fileName)
	mode := logFileMode
	if l.mode != 0 {
		mode = l.mode
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, mode) //nolint:gosec // G302, G304: the operator sets the path, and the group can read the log file.
	if err != nil {
		return err
	}

	if l.mode != 0 {
		if chmodErr := f.Chmod(l.mode); chmodErr != nil {
			return errors.Join(chmodErr, f.Close())
		}
	}

	stat, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	l.file = f
	l.lastCreated = l.createTime(stat)
	l.bytesWritten = 0
	return nil
}

// renameCurrentFile gives the current file the name of a rotated file.
func (l *LogFile) renameCurrentFile() error {
	currentPath := filepath.Join(l.logPath, l.fileName)
	oldName := fmt.Sprintf(l.fileNamePattern(), strconv.FormatInt(time.Now().UnixNano(), 10))
	return os.Rename(currentPath, filepath.Join(l.logPath, oldName))
}

// rotate rotates the file if it has the maximum number of bytes or if its
// time is over. It opens the new file before it removes the old files. If
// it cannot remove an old file, the log continues.
func (l *LogFile) rotate() error {
	full := l.maxBytes > 0 && l.bytesWritten >= int64(l.maxBytes)
	if !full && time.Since(l.lastCreated) < l.duration {
		return nil
	}

	// The rotation continues after an error, so that the log does not stop
	// on a closed file.
	closeErr := l.file.Close()
	l.file = nil
	renameErr := l.renameCurrentFile()
	if err := l.openNew(); err != nil {
		return errors.Join(closeErr, renameErr, err)
	}
	if renameErr != nil {
		return errors.Join(closeErr, renameErr)
	}
	return errors.Join(closeErr, l.pruneFiles())
}

// pruneFiles removes the oldest rotated files, so that maxFiles remain.
func (l *LogFile) pruneFiles() error {
	if l.maxFiles == 0 {
		return nil
	}

	pattern := filepath.Join(l.logPath, fmt.Sprintf(l.fileNamePattern(), "*"))
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return err
	}

	switch {
	case l.maxFiles < 0:
		return removeFiles(matches)
	case len(matches) < l.maxFiles:
		return nil
	}

	sort.Strings(matches)
	last := len(matches) - l.maxFiles
	return removeFiles(matches[:last])
}

// removeFiles removes each file. It stops at the first error.
func removeFiles(files []string) error {
	for _, file := range files {
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	return nil
}

// Write writes b to the log file. It opens the file at the first write and
// rotates the file when necessary. It counts only the bytes that it wrote.
func (l *LogFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if l.file == nil {
		if err := l.openNew(); err != nil {
			return 0, err
		}
	}
	rotateErr := l.rotate()
	if l.file == nil {
		return 0, rotateErr
	}
	n, err := l.file.Write(b)
	l.bytesWritten += int64(n)
	return n, errors.Join(rotateErr, err)
}
