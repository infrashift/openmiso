// SPDX-License-Identifier: MPL-2.0

package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func readEvents(t *testing.T, path string) []Event {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: the test sets the path.
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	var events []Event
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var e Event
		require.NoError(t, json.Unmarshal(lines.Bytes(), &e), lines.Text())
		events = append(events, e)
	}
	require.NoError(t, lines.Err())
	return events
}

// TestEvent_JSON checks the field names that the public documents give.
func TestEvent_JSON(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 5, time.UTC)
	e := NewEvent("id-1", now, OperationComplete,
		Auth{AccessorID: "acc", Description: "d", CreateTime: &now},
		Request{ID: "id-2", Operation: "GET", Endpoint: "/v1/x", RemoteAddr: "127.0.0.1:1", UserAgent: "ua", Host: "h"})
	e.Payload.Response = &Response{Status: "200"}
	out, err := json.Marshal(e)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"created_at": "2026-12-15T12:00:00.000000005Z", "event_type": "audit",
		"payload": {
			"id": "id-1", "version": "1", "type": "HTTPEvent", "timestamp": "2026-12-15T12:00:00.000000005Z",
			"auth": {"accessor_id": "acc", "description": "d", "create_time": "2026-12-15T12:00:00.000000005Z"},
			"request": {"id": "id-2", "operation": "GET", "endpoint": "/v1/x", "remote_addr": "127.0.0.1:1", "user_agent": "ua", "host": "h"},
			"response": {"status": "200"}, "stage": "OperationComplete"
		}}`, string(out))
}

func TestLog_ConcurrentWritesAndMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	l, err := Open([]SinkConfig{{Name: "a", Path: path, Mode: 0o660, RotateBytes: 1 << 20}})
	require.NoError(t, err)
	const writers, each = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for range writers {
		wg.Go(func() {
			for range each {
				e := NewEvent("id", time.Now(), OperationStart, Auth{}, Request{Endpoint: "/v1/a\nb"})
				errs <- l.Write(&e)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.Len(t, readEvents(t, path), writers*each, "each event is one line")

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o660), info.Mode().Perm(), "the umask does not change the mode")

	require.NoError(t, l.Close())
	e := NewEvent("id", time.Now(), OperationStart, Auth{}, Request{})
	require.ErrorIs(t, l.Write(&e), os.ErrClosed)
}

func TestLog_Rotation(t *testing.T) {
	dir := t.TempDir()
	l, err := Open([]SinkConfig{{Name: "a", Path: filepath.Join(dir, "audit.json"), Mode: DefaultMode, RotateBytes: 1, RotateMaxFiles: 2}})
	require.NoError(t, err)
	for range 6 {
		e := NewEvent("id", time.Now(), OperationStart, Auth{}, Request{})
		require.NoError(t, l.Write(&e))
	}
	require.NoError(t, l.Close())
	rotated, err := filepath.Glob(filepath.Join(dir, "audit-*.json"))
	require.NoError(t, err)
	require.Len(t, rotated, 2)
	for _, path := range append(rotated, filepath.Join(dir, "audit.json")) {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		require.Equal(t, DefaultMode, info.Mode().Perm())
		require.Len(t, readEvents(t, path), 1)
	}
}

// TestLog_OneSinkFails checks that an error of one sink does not stop the
// other sink.
func TestLog_OneSinkFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	l, err := Open([]SinkConfig{{Name: "full", Path: "/dev/full"}, {Name: "ok", Path: path, Mode: DefaultMode, RotateBytes: 1 << 20}})
	require.NoError(t, err)
	e := NewEvent("id", time.Now(), OperationStart, Auth{}, Request{})
	require.ErrorContains(t, l.Write(&e), `audit sink "full"`)
	require.NoError(t, l.Close())
	require.Len(t, readEvents(t, path), 1)

	_, err = Open([]SinkConfig{{Name: "a", Path: filepath.Join(t.TempDir(), "none", "audit.json"), RotateBytes: 1}})
	require.ErrorContains(t, err, `audit sink "a"`)
}
