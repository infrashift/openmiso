// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package testutil

import (
	"os/exec"
	"testing"
)

// TestTestServer_CleanupStopsServer verifies that the cleanup of a test stops
// a server that the test did not stop. Before, a test that failed before its
// call to Stop left the miso process alive after the test binary stopped.
func TestTestServer_CleanupStopsServer(t *testing.T) {
	if _, err := exec.LookPath("miso"); err != nil {
		t.Skip("miso is not on PATH: run 'zmake dev'")
	}

	var server *TestServer
	t.Run("start without stop", func(t *testing.T) {
		var err error
		server, err = NewTestServerConfigT(t, nil)
		if err != nil {
			t.Fatalf("start the test server: %v", err)
		}
	})

	if server == nil {
		t.Fatal("the subtest did not start a server")
	}
	if server.cmd.ProcessState == nil {
		t.Fatal("the server process still runs after the cleanup of the subtest")
	}
	// The agent exits with status 1 after SIGINT, so do not expect nil.
	first := server.stopErr
	if err := server.Stop(); err != first { //nolint:errorlint // the same error value
		t.Fatalf("a second Stop must return the result of the first: got %v, want %v", err, first)
	}
}
