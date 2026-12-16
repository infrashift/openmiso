// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

// RotatedFileConfig is the configuration of OpenRotatedFile.
type RotatedFileConfig struct {
	Path string
	// Mode is the exact mode of each file. The umask does not change it.
	Mode os.FileMode
	// Duration is the time between two rotations. Zero gives no limit.
	Duration time.Duration
	// MaxBytes is the size that starts a rotation. Zero gives no limit.
	MaxBytes int
	// MaxFiles is the number of rotated files to keep. Zero keeps all.
	MaxFiles int
}

// OpenRotatedFile opens the file of config and removes the old rotated files.
func OpenRotatedFile(config RotatedFileConfig) (*LogFile, error) {
	dir, name := filepath.Split(config.Path)
	if name == "" {
		return nil, fmt.Errorf("the path %q has no file name", config.Path)
	}
	duration := config.Duration
	if duration == 0 {
		duration = math.MaxInt64
	}
	f := &LogFile{
		fileName: name, logPath: dir, mode: config.Mode, duration: duration,
		maxBytes: config.MaxBytes, maxFiles: config.MaxFiles,
	}
	if err := f.openNew(); err != nil {
		return nil, err
	}
	if err := f.pruneFiles(); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// Close closes the file. A later write gives os.ErrClosed.
func (l *LogFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}
