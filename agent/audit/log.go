// SPDX-License-Identifier: MPL-2.0

package audit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// DefaultMode is the mode of an audit log file. Only the user of the agent
// can read it.
const DefaultMode os.FileMode = 0o600

const devicePrefix = "/dev/"

// SinkConfig is the configuration of one audit log file.
type SinkConfig struct {
	Name string
	// Path is the name of the file. A path below /dev is a device, for
	// example /dev/stdout. A device has no rotation.
	Path string
	Mode os.FileMode
	// RotateDuration and RotateBytes are the limits of one file. Zero gives
	// no limit. A file needs at least one of them.
	RotateDuration time.Duration
	RotateBytes    int
	// RotateMaxFiles is the number of rotated files to keep. Zero keeps all.
	RotateMaxFiles int
}

func (c *SinkConfig) isDevice() bool { return strings.HasPrefix(c.Path, devicePrefix) }

// Check gives an error when the agent cannot use the sink.
func (c *SinkConfig) Check() error {
	rotates := c.RotateDuration != 0 || c.RotateBytes != 0
	switch {
	case c.Path == "":
		return errors.New("path is necessary")
	case strings.HasSuffix(c.Path, "/"):
		return fmt.Errorf("path %q must have a file name", c.Path)
	case c.RotateDuration < 0, c.RotateBytes < 0, c.RotateMaxFiles < 0:
		return errors.New("rotate_duration, rotate_bytes and rotate_max_files must not be negative")
	case c.isDevice() && (rotates || c.RotateMaxFiles != 0):
		return fmt.Errorf("path %q is a device, so it cannot have a rotate setting", c.Path)
	case !c.isDevice() && !rotates:
		return errors.New("rotate_duration or rotate_bytes is necessary")
	default:
		return nil
	}
}

type sink struct {
	name string
	w    io.WriteCloser
}

// Log writes each event to all its sinks. It is safe for concurrent use.
type Log struct {
	sinks []sink
}

// Open opens each sink. When one sink fails, it closes the others.
func Open(configs []SinkConfig) (*Log, error) {
	l := &Log{sinks: make([]sink, 0, len(configs))}
	for i := range configs {
		w, err := openSink(&configs[i])
		if err != nil {
			err = fmt.Errorf("audit sink %q: %w", configs[i].Name, err)
			return nil, errors.Join(err, l.Close())
		}
		l.sinks = append(l.sinks, sink{name: configs[i].Name, w: w})
	}
	return l, nil
}

// standardStream is a stream of the process. Close does not close it.
type standardStream struct{ io.Writer }

func (standardStream) Close() error { return nil }

func openSink(c *SinkConfig) (io.WriteCloser, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	switch {
	case c.Path == "/dev/stdout":
		// A service manager can connect the stream to a socket. The process
		// cannot open the path of a socket.
		return standardStream{os.Stdout}, nil
	case c.Path == "/dev/stderr":
		return standardStream{os.Stderr}, nil
	case c.isDevice():
		return os.OpenFile(c.Path, os.O_APPEND|os.O_WRONLY, 0)
	default:
		return logging.OpenRotatedFile(logging.RotatedFileConfig{
			Path: c.Path, Mode: c.Mode, Duration: c.RotateDuration, MaxBytes: c.RotateBytes, MaxFiles: c.RotateMaxFiles,
		})
	}
}

// Write writes e as one line to each sink. It tries each sink, also after an
// error.
func (l *Log) Write(e *Event) error {
	assert.That(e != nil, "the audit event must be set")
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("failed to encode the audit event: %w", err)
	}
	line = append(line, '\n')
	var errs error
	for _, s := range l.sinks {
		// One write for each line keeps the lines of two requests apart.
		if _, err := s.w.Write(line); err != nil {
			errs = errors.Join(errs, fmt.Errorf("audit sink %q: %w", s.name, err))
		}
	}
	return errs
}

// Close closes each sink.
func (l *Log) Close() error {
	var errs error
	for _, s := range l.sinks {
		errs = errors.Join(errs, s.w.Close())
	}
	return errs
}
