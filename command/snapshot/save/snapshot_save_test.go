// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package save

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

func TestSnapshotSaveCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestSnapshotSaveCommand_Validation(t *testing.T) {
	t.Parallel()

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
		ui := cli.NewMockUi()
		c := New(ui)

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

// TestSnapshotSaveCommand_AppendFileNameBadClient verifies that the command
// shows the client error and does not panic. Before the fix, the command used
// the nil client to get the datacenter.
func TestSnapshotSaveCommand_AppendFileNameBadClient(t *testing.T) {
	t.Parallel()

	dir := testutil.TempDir(t, "snapshot")
	file := filepath.Join(dir, "backup.tgz")

	for _, value := range []string{"dc", "version"} {
		ui := cli.NewMockUi()
		c := New(ui)
		args := []string{
			"-token-file=" + filepath.Join(dir, "no-such-token-file"),
			"-append-filename=" + value,
			file,
		}

		code := c.Run(args)
		require.Equal(t, 1, code, value)
		require.Contains(t, ui.ErrorWriter.String(), "Error connecting to OpenMiso agent", value)

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, entries, value)
	}
}

// TestSnapshotSaveCommand_AppendFileNameBadDatacenter verifies that the
// command does not panic when the datacenter of the agent is not a string.
// Before the fix, an unchecked type assertion caused a panic.
func TestSnapshotSaveCommand_AppendFileNameBadDatacenter(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/agent/self" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if _, err := w.Write([]byte(`{"Config": {"Datacenter": 5}}`)); err != nil {
			t.Errorf("write of the fake response failed: %v", err)
		}
	}))
	t.Cleanup(srv.Close)

	ui := cli.NewMockUi()
	c := New(ui)
	dir := testutil.TempDir(t, "snapshot")
	args := []string{
		"-http-addr=" + srv.Listener.Addr().String(),
		"-append-filename=dc",
		filepath.Join(dir, "backup.tgz"),
	}

	code := c.Run(args)
	require.Equal(t, 1, code)
	require.Contains(t, ui.ErrorWriter.String(), "Error saving snapshot")
}

func TestSnapshotSaveCommandWithAppendFileNameFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	ui := cli.NewMockUi()
	c := New(ui)

	dir := testutil.TempDir(t, "snapshot")
	file := filepath.Join(dir, "backup.tgz")
	args := []string{
		"-append-filename=version,dc",
		"-http-addr=" + a.HTTPAddr(),
		file,
	}

	// We need to use the self endpoint here for ENT, which returns the product suffix (+ent)
	self, err := client.Agent().Self()
	require.NoError(t, err)

	cfg, ok := self["Config"]
	require.True(t, ok)

	dc, ok := cfg["Datacenter"]
	require.True(t, ok)

	datacenter, ok := dc.(string)
	require.True(t, ok)

	operatorHealth, err := client.Operator().AutopilotServerHealth(nil)
	require.NoError(t, err)

	var version string
	for i := range operatorHealth.Servers {
		if operatorHealth.Servers[i].Leader {
			version = operatorHealth.Servers[i].Version
		}
	}

	newFilePath := filepath.Join(dir, "backup"+"-"+version+"-"+datacenter+".tgz")

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	fi, err := os.Stat(newFilePath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fi.Mode())

	restoreFile(t, client, newFilePath)
}

// restoreFile sends the snapshot in the file to the agent of the client.
func restoreFile(t *testing.T, client *api.Client, file string) {
	t.Helper()
	data, err := os.ReadFile(file) //nolint:gosec // G304: the test makes the path.
	require.NoError(t, err)

	require.NoError(t, client.Snapshot().Restore(nil, bytes.NewReader(data)))
}

func TestSnapshotSaveCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	ui := cli.NewMockUi()
	c := New(ui)

	dir := testutil.TempDir(t, "snapshot")
	file := filepath.Join(dir, "backup.tgz")
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		file,
	}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	fi, err := os.Stat(file)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), fi.Mode())

	restoreFile(t, client, file)
}

func TestSnapshotSaveCommand_TruncatedStream(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	client := a.Client()

	// Put 64K of random data in the KV store. The snapshot then has data in it.
	{
		blob := make([]byte, 64*1024)
		_, err := rand.Read(blob)
		require.NoError(t, err)

		_, err = client.KV().Put(&api.KVPair{Key: "blob", Value: blob}, nil)
		require.NoError(t, err)
	}

	// Do a manual snapshot so we can send back roughly reasonable data.
	var inputData []byte
	{
		rc, _, err := client.Snapshot().Save(nil)
		require.NoError(t, err)

		inputData, err = io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
	}

	var fakeResult atomic.Value

	// Run a fake webserver to pretend to be the snapshot API.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/snapshot" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if req.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		raw := fakeResult.Load()
		if raw == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		data, ok := raw.([]byte)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if _, err := w.Write(data); err != nil {
			t.Errorf("write of the fake snapshot failed: %v", err)
		}
	}))
	t.Cleanup(srv.Close)

	// Wait until the server accepts connections.
	retry.Run(t, func(r *retry.R) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/not-real", http.NoBody)
		require.NoError(r, err)
		resp, err := srv.Client().Do(req)
		require.NoError(r, err)
		require.NoError(r, resp.Body.Close())
		require.Equal(r, http.StatusNotFound, resp.StatusCode)
	})

	dir := testutil.TempDir(t, "snapshot")

	for _, removeBytes := range []int{200, 16, 8, 4, 2, 1} {
		t.Run(fmt.Sprintf("truncate %d bytes from end", removeBytes), func(t *testing.T) {
			// Lop off part of the end.
			data := inputData[0 : len(inputData)-removeBytes]

			fakeResult.Store(data)

			ui := cli.NewMockUi()
			c := New(ui)

			file := filepath.Join(dir, "backup.tgz")
			args := []string{
				"-http-addr=" + srv.Listener.Addr().String(), // point to the fake
				file,
			}

			code := c.Run(args)
			require.Equal(t, 1, code, "expected non-zero exit")

			output := ui.ErrorWriter.String()
			require.Contains(t, output, "Error verifying snapshot file")
			require.Contains(t, output, "EOF")

			// The command must not make the file.
			_, err := os.Stat(file)
			require.Error(t, err, "file is not supposed to exist")
			require.True(t, os.IsNotExist(err), "file is not supposed to exist")

			// also check that the unverified inputs are gone as well
			_, err = os.Stat(file + ".unverified")
			require.Error(t, err, "unverified file is not supposed to exist")
			require.True(t, os.IsNotExist(err), "unverified file is not supposed to exist")
		})
	}
}
