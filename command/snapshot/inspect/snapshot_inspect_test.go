// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package inspect

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"
)

// update makes the tests write the current output to the golden files.
var update = flag.Bool("update", false, "update golden files")

// golden returns the expected data from the golden file. With the -update
// flag, it writes the data to the golden file first.
func golden(t *testing.T, name, got string) string {
	t.Helper()

	golden := filepath.Join("testdata", name+".golden")
	if *update && got != "" {
		err := os.WriteFile(golden, []byte(got), 0o600)
		require.NoError(t, err)
	}

	expected, err := os.ReadFile(golden) //nolint:gosec // G304: the test makes the path from the test name.
	require.NoError(t, err)

	return string(expected)
}

func TestSnapshotInspectCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestSnapshotInspectCommand_Validation(t *testing.T) {
	t.Parallel()
	ui := cli.NewMockUi()
	c := New(ui)

	cases := map[string]struct {
		args   []string
		output string
	}{
		"no file": {
			[]string{},
			"Missing FILE argument",
		},
		"extra args": {
			[]string{"foo", "bar", "baz"},
			"Too many arguments",
		},
	}

	for name, tc := range cases {
		// Clear the buffers before each case.
		if ui.ErrorWriter != nil {
			ui.ErrorWriter.Reset()
		}
		if ui.OutputWriter != nil {
			ui.OutputWriter.Reset()
		}

		code := c.Run(tc.args)
		if code == 0 {
			t.Errorf("%s: expected non-zero exit", name)
		}

		output := ui.ErrorWriter.String()
		if !strings.Contains(output, tc.output) {
			t.Errorf("%s: expected %q to contain %q", name, output, tc.output)
		}
	}
}

func TestSnapshotInspectCommand(t *testing.T) {
	snapFile := "./testdata/backup.snap"

	// Inspect the snapshot
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{snapFile}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	want := golden(t, t.Name(), ui.OutputWriter.String())
	require.Equal(t, want, ui.OutputWriter.String())
}

func TestSnapshotInspectKVDetailsCommand(t *testing.T) {
	snapFile := "./testdata/backupWithKV.snap"

	// Inspect the snapshot
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{"-kvdetails", snapFile}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	want := golden(t, t.Name(), ui.OutputWriter.String())
	require.Equal(t, want, ui.OutputWriter.String())
}

func TestSnapshotInspectKVDetailsDepthCommand(t *testing.T) {
	snapFile := "./testdata/backupWithKV.snap"

	// Inspect the snapshot
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{"-kvdetails", "-kvdepth", "3", snapFile}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	want := golden(t, t.Name(), ui.OutputWriter.String())
	require.Equal(t, want, ui.OutputWriter.String())
}

func TestSnapshotInspectKVDetailsDepthFilterCommand(t *testing.T) {
	snapFile := "./testdata/backupWithKV.snap"

	// Inspect the snapshot
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{"-kvdetails", "-kvdepth", "3", "-kvfilter", "vault/logical", snapFile}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	want := golden(t, t.Name(), ui.OutputWriter.String())
	require.Equal(t, want, ui.OutputWriter.String())
}

// TestSnapshotInspectCommandRaw tests a snapshot that the command reads
// directly from a raft data directory.
func TestSnapshotInspectCommandRaw(t *testing.T) {
	snapFile := "./testdata/raw/state.bin"

	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{snapFile}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	want := golden(t, t.Name(), ui.OutputWriter.String())
	require.Equal(t, want, ui.OutputWriter.String())
}

func TestSnapshotInspectInvalidFile(t *testing.T) {
	// Try to open a file that is not a snapshot.
	snapFile := "./testdata/TestSnapshotInspectCommand.golden"

	// Inspect the snapshot
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{snapFile}

	code := c.Run(args)
	// Make sure that the command returns an error code and does not panic.
	// The old code had a panic here.
	if code == 0 {
		t.Fatalf("expected an error code")
	}
}

// TestSnapshotInspectNegativeKVDepth verifies that the command rejects a
// negative -kvdepth value. Before the fix, the value caused a panic.
func TestSnapshotInspectNegativeKVDepth(t *testing.T) {
	t.Parallel()
	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{"-kvdetails", "-kvdepth", "-1", "./testdata/backupWithKV.snap"}

	code := c.Run(args)
	require.Equal(t, 1, code)
	require.Contains(t, ui.ErrorWriter.String(), "Invalid -kvdepth value -1")
	require.Empty(t, ui.OutputWriter.String())
}

// TestSnapshotInspectKVEnhanceBadEntry verifies that a KV entry with an
// unexpected structure gives an error. Before the fix, it caused a panic.
func TestSnapshotInspectKVEnhanceBadEntry(t *testing.T) {
	t.Parallel()
	cases := map[string]interface{}{
		"entry is not a map": "not a map",
		"key is not a text":  map[string]interface{}{"Key": 5},
	}
	for name, val := range cases {
		c := New(cli.NewMockUi())
		c.kvDetails = true
		info := SnapshotInfo{StatsKV: make(map[string]typeStats)}

		err := c.kvEnhance("KVS", val, 1, &info)
		require.Error(t, err, name)
		require.Empty(t, info.StatsKV, name)
		require.Zero(t, info.TotalSizeKV, name)
	}
}

// TestCountingReaderDataWithEOF verifies that the reader counts the bytes
// that a read returns together with an error.
func TestCountingReaderDataWithEOF(t *testing.T) {
	t.Parallel()
	cr := &countingReader{wrappedReader: iotest.DataErrReader(strings.NewReader("abcdef"))}

	data, err := io.ReadAll(cr)
	require.NoError(t, err)
	require.Equal(t, "abcdef", string(data))
	require.Equal(t, 6, cr.read)
}
