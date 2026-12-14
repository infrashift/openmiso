// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"io"
	"sync"
)

// GatedWriter is an io.Writer that keeps all the data in a buffer until
// Flush. After Flush it writes directly to Writer.
type GatedWriter struct {
	Writer io.Writer

	buf   [][]byte
	flush bool
	lock  sync.RWMutex
}

// Flush writes the buffered data to Writer, then stops the buffer. It holds
// the lock during the writes, so the buffered data goes out before the data
// of later writes. It ignores the write errors, as the log outputs do.
func (w *GatedWriter) Flush() {
	w.lock.Lock()
	defer w.lock.Unlock()
	for _, p := range w.buf {
		_, _ = w.Writer.Write(p) //nolint:errcheck // The log output has no place to report its own error. semscope: allow(NASA-P10-07) the log output has no place to report its own error.
	}
	w.buf = nil
	w.flush = true
}

// Write writes p to Writer after Flush. Before Flush it keeps a copy of p in
// the buffer.
func (w *GatedWriter) Write(p []byte) (int, error) {
	// After Flush the writes do not use the buffer. Only a read lock is
	// necessary.
	w.lock.RLock()
	if w.flush {
		w.lock.RUnlock()
		return w.Writer.Write(p)
	}
	w.lock.RUnlock()

	w.lock.Lock()
	defer w.lock.Unlock()

	// Flush can occur between the two locks, so check again.
	if w.flush {
		return w.Writer.Write(p)
	}

	p2 := make([]byte, len(p))
	copy(p2, p)
	w.buf = append(w.buf, p2)
	return len(p), nil
}
