// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package logging

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatedWriter(t *testing.T) {
	buf := new(bytes.Buffer)
	w := &GatedWriter{Writer: buf}
	for _, line := range []string{"foo\n", "bar\n"} {
		n, err := w.Write([]byte(line))
		require.NoError(t, err)
		require.Equal(t, len(line), n)
	}
	require.Empty(t, buf.String())

	w.Flush()
	require.Equal(t, "foo\nbar\n", buf.String())

	_, err := w.Write([]byte("baz\n"))
	require.NoError(t, err)
	require.Equal(t, "foo\nbar\nbaz\n", buf.String())
}

// orderWriter keeps the order of the writes. The write of the line block
// waits until release closes.
type orderWriter struct {
	mu      sync.Mutex
	lines   []string
	block   string
	started chan struct{}
	release chan struct{}
}

func (o *orderWriter) Write(p []byte) (int, error) {
	if string(p) == o.block {
		close(o.started)
		<-o.release
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.lines = append(o.lines, string(p))
	return len(p), nil
}

// TestGatedWriter_FlushKeepsOrder checks that a write during Flush goes out
// after the buffered lines.
func TestGatedWriter_FlushKeepsOrder(t *testing.T) {
	out := &orderWriter{block: "first\n", started: make(chan struct{}), release: make(chan struct{})}
	w := &GatedWriter{Writer: out}
	_, err := w.Write([]byte("first\n"))
	require.NoError(t, err)
	_, err = w.Write([]byte("second\n"))
	require.NoError(t, err)

	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		w.Flush()
	}()
	<-out.started

	late := make(chan error, 1)
	go func() {
		_, err := w.Write([]byte("late\n"))
		late <- err
	}()
	// Give the late write time to go out before the buffered lines. With
	// the lock in Flush, it waits.
	time.Sleep(50 * time.Millisecond)
	close(out.release)
	<-flushed
	require.NoError(t, <-late)

	out.mu.Lock()
	defer out.mu.Unlock()
	require.Equal(t, []string{"first\n", "second\n", "late\n"}, out.lines)
}
