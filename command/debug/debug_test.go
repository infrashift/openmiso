// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package debug

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
	"gotest.tools/v3/fs"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/testrpc"
)

func TestDebugCommand_Help_TextContainsNoTabs(t *testing.T) {
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestDebugCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	testDir := testutil.TempDir(t, "debug")

	a := agent.NewTestAgent(t, `
		enable_debug: true
	`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	it := &incrementalTime{
		base: time.Date(2021, 7, 8, 9, 10, 11, 0, time.UTC),
	}
	cmd.timeNow = it.Now

	outputPath := fmt.Sprintf("%s/debug", testDir)
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-output=" + outputPath,
		"-duration=2s",
		"-interval=1s",
		"-archive=false",
	}

	code := cmd.Run(args)
	require.Equal(t, 0, code)
	require.Equal(t, "", ui.ErrorWriter.String())

	// The command sets the mode of each file and directory. The umask of the
	// process does not change the expected modes.
	expected := fs.Expected(t,
		wantDir("debug",
			wantFile("index.json", fs.MatchFileContent(validIndexJSON)),
			wantFile("agent.json", fs.MatchFileContent(validJSON)),
			wantFile("host.json", fs.MatchFileContent(validJSON)),
			wantFile("members.json", fs.MatchFileContent(validJSON)),
			wantFile("metrics.json", fs.MatchAnyFileContent),
			wantFile("miso.log", fs.MatchFileContent(validLogFile)),
			wantFile("profile.prof", fs.MatchFileContent(validProfileData)),
			wantFile("trace.out", fs.MatchAnyFileContent),
			wantDir("2021-07-08T09-10-12Z",
				wantFile("goroutine.prof", fs.MatchFileContent(validProfileData)),
				wantFile("heap.prof", fs.MatchFileContent(validProfileData))),
			wantDir("2021-07-08T09-10-13Z",
				wantFile("goroutine.prof", fs.MatchFileContent(validProfileData)),
				wantFile("heap.prof", fs.MatchFileContent(validProfileData))),
			// Ignore the other interval directories. They are the same as
			// the first two.
			fs.MatchExtraFiles))
	assert.Assert(t, fs.Equal(testDir, expected))

	require.Equal(t, "", ui.ErrorWriter.String(), "expected no error output")
}

// wantFile returns the expected file name with the mode debugFileMode and the
// content check ops.
func wantFile(name string, ops ...fs.PathOp) fs.PathOp {
	return fs.WithFile(name, "", append([]fs.PathOp{fs.WithMode(debugFileMode)}, ops...)...)
}

// wantDir returns the expected directory name with the mode debugDirMode and
// the content ops.
func wantDir(name string, ops ...fs.PathOp) fs.PathOp {
	return fs.WithDir(name, append([]fs.PathOp{fs.WithMode(debugDirMode)}, ops...)...)
}

func validLogFile(raw []byte) fs.CompareResult {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		logLine := scanner.Text()
		if !validateLogLine([]byte(logLine)) {
			return cmp.ResultFailure(fmt.Sprintf("log line is not valid %s", logLine))
		}
	}
	if scanner.Err() != nil {
		return cmp.ResultFailure(scanner.Err().Error())
	}
	return cmp.ResultSuccess
}

func validIndexJSON(raw []byte) fs.CompareResult {
	var target debugIndex
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&target); err != nil {
		return cmp.ResultFailure(err.Error())
	}
	return cmp.ResultSuccess
}

func validJSON(raw []byte) fs.CompareResult {
	var target interface{}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&target); err != nil {
		return cmp.ResultFailure(err.Error())
	}
	return cmp.ResultSuccess
}

func validProfileData(raw []byte) fs.CompareResult {
	if _, err := profile.ParseData(raw); err != nil {
		return cmp.ResultFailure(err.Error())
	}
	return cmp.ResultSuccess
}

type incrementalTime struct {
	base time.Time
	next int64
}

func (t *incrementalTime) Now() time.Time {
	t.next++
	return t.base.Add(time.Duration(t.next) * time.Second)
}

func TestDebugCommand_Archive(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	testDir := testutil.TempDir(t, "debug")

	a := agent.NewTestAgent(t, `
		enable_debug: true
	`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	outputPath := fmt.Sprintf("%s/debug", testDir)
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-output=" + outputPath,
		"-capture=agent",
	}

	code := cmd.Run(args)
	require.Equal(t, 0, code)
	require.Equal(t, "", ui.ErrorWriter.String())

	archivePath := outputPath + debugArchiveExtension
	file, err := os.Open(archivePath) //nolint:gosec // G304: the test makes the path in its own temporary directory.
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })

	// The archive can contain sensitive data, so only the owner can read it.
	info, err := file.Stat()
	require.NoError(t, err)
	require.Equal(t, debugFileMode, info.Mode().Perm())

	gz, err := gzip.NewReader(file)
	require.NoError(t, err)
	tr := tar.NewReader(gz)

	for {
		h, err := tr.Next()
		switch {
		case errors.Is(err, io.EOF):
			return
		case err != nil:
			t.Fatalf("failed to read file in archive: %s", err)
		}

		// ignore the outer directory
		if h.Name == "debug" {
			continue
		}

		// The archive contains only the one capture target and the index.
		if h.Name != "debug/agent.json" && h.Name != "debug/index.json" {
			t.Fatalf("archive contents do not match: %s", h.Name)
		}
	}
}

func TestDebugCommand_ArgsBad(t *testing.T) {
	ui := cli.NewMockUi()
	cmd := New(ui)

	args := []string{"foo", "bad"}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("should exit non-zero, got code: %d", code)
	}

	errOutput := ui.ErrorWriter.String()
	if !strings.Contains(errOutput, "Too many arguments") {
		t.Errorf("expected error output, got %q", errOutput)
	}
}

func TestDebugCommand_InvalidFlags(t *testing.T) {
	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	outputPath := ""
	args := []string{
		"-invalid=value",
		"-output=" + outputPath,
		"-duration=100ms",
		"-interval=50ms",
	}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("should exit non-zero, got code: %d", code)
	}

	errOutput := ui.ErrorWriter.String()
	if !strings.Contains(errOutput, "==> Error parsing flags: flag provided but not defined:") {
		t.Errorf("expected error output, got %q", errOutput)
	}
}

func TestDebugCommand_OutputPathBad(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := agent.NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	outputPath := ""
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-output=" + outputPath,
		"-duration=100ms",
		"-interval=50ms",
	}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("should exit non-zero, got code: %d", code)
	}

	errOutput := ui.ErrorWriter.String()
	if !strings.Contains(errOutput, "no such file or directory") {
		t.Errorf("expected error output, got %q", errOutput)
	}
}

func TestDebugCommand_OutputPathExists(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	testDir := testutil.TempDir(t, "debug")

	a := agent.NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	outputPath := fmt.Sprintf("%s/debug", testDir)
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-output=" + outputPath,
		"-duration=100ms",
		"-interval=50ms",
	}

	// Make a directory that conflicts with the output path
	err := os.Mkdir(outputPath, 0o700)
	if err != nil {
		t.Fatalf("duplicate test directory creation failed: %s", err)
	}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("should exit non-zero, got code: %d", code)
	}

	errOutput := ui.ErrorWriter.String()
	if !strings.Contains(errOutput, "directory already exists") {
		t.Errorf("expected error output, got %q", errOutput)
	}
}

func TestDebugCommand_CaptureTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	cases := map[string]struct {
		// targets are the values of the -capture flag.
		targets []string
		// files must exist after the command runs.
		files []string
		// excludedFiles must not exist after the command runs.
		excludedFiles []string
	}{
		"single": {
			[]string{"agent"},
			[]string{"agent.json"},
			[]string{"host.json", "members.json"},
		},
		"static": {
			[]string{"agent", "host", "cluster"},
			[]string{"agent.json", "host.json", "members.json"},
			[]string{"metrics.json"},
		},
		"metrics-only": {
			[]string{"metrics"},
			[]string{"metrics.json"},
			[]string{"agent.json", "host.json", "members.json"},
		},
		"all-but-pprof": {
			[]string{
				"metrics",
				"logs",
				"host",
				"agent",
				"cluster",
			},
			[]string{
				"host.json",
				"agent.json",
				"members.json",
				"metrics.json",
				"miso.log",
			},
			[]string{},
		},
	}

	for name, tc := range cases {
		testDir := testutil.TempDir(t, "debug")

		a := agent.NewTestAgent(t, `
			enable_debug: true
		`)

		t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
		testrpc.WaitForLeader(t, a.RPC, "dc1")

		ui := cli.NewMockUi()
		cmd := New(ui)
		cmd.validateTiming = false

		outputPath := fmt.Sprintf("%s/debug-%s", testDir, name)
		args := make([]string, 0, 5+len(tc.targets))
		args = append(args,
			"-http-addr="+a.HTTPAddr(),
			"-output="+outputPath,
			"-archive=false",
			"-duration=100ms",
			"-interval=50ms",
		)
		for _, t := range tc.targets {
			args = append(args, "-capture="+t)
		}

		if code := cmd.Run(args); code != 0 {
			t.Fatalf("should exit 0, got code: %d", code)
		}

		errOutput := ui.ErrorWriter.String()
		if errOutput != "" {
			t.Errorf("expected no error output, got %q", errOutput)
		}

		// Verify that the command wrote the debug data.
		_, err := os.Stat(outputPath)
		if err != nil {
			t.Fatalf("output path should exist: %s", err)
		}

		// Verify that the captured static files exist.
		for _, f := range tc.files {
			matches, err := filepath.Glob(fmt.Sprintf("%s/%s", outputPath, f))
			require.NoError(t, err)
			if len(matches) == 0 {
				t.Fatalf("%s: output data should exist for %s", name, f)
			}
		}

		// Verify that the excluded files do not exist.
		for _, f := range tc.excludedFiles {
			matches, err := filepath.Glob(fmt.Sprintf("%s/%s", outputPath, f))
			require.NoError(t, err)
			if len(matches) > 0 {
				t.Fatalf("%s: output data should not exist for %s", name, f)
			}
		}
	}
}

func validateLogLine(content []byte) bool {
	fields := strings.SplitN(string(content), " ", 2)
	if len(fields) != 2 {
		return false
	}
	const logTimeFormat = "2006-01-02T15:04:05.000"
	t := content[:len(logTimeFormat)]
	_, err := time.Parse(logTimeFormat, string(t))
	if err != nil {
		return false
	}
	re := regexp.MustCompile(`(\[(ERROR|WARN|INFO|DEBUG|TRACE)]) (.*?): (.*)`)
	return re.MatchString(fields[1])
}

func TestDebugCommand_Prepare_ValidateTiming(t *testing.T) {
	cases := map[string]struct {
		duration string
		interval string
		expected string
	}{
		"both": {
			duration: "20ms",
			interval: "10ms",
			expected: "duration must be longer",
		},
		"short interval": {
			duration: "10s",
			interval: "10ms",
			expected: "interval must be longer",
		},
		"lower duration": {
			duration: "20s",
			interval: "30s",
			expected: "must be longer than interval",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ui := cli.NewMockUi()
			cmd := New(ui)

			args := []string{
				"-duration=" + tc.duration,
				"-interval=" + tc.interval,
			}
			err := cmd.flags.Parse(args)
			require.NoError(t, err)

			_, err = cmd.prepare()
			testutil.RequireErrorContains(t, err, tc.expected)
		})
	}
}

func TestDebugCommand_DebugDisabled(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	testDir := testutil.TempDir(t, "debug")

	a := agent.NewTestAgent(t, `
		enable_debug: false
	`)
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	cmd := New(ui)
	cmd.validateTiming = false

	outputPath := fmt.Sprintf("%s/debug", testDir)
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-output=" + outputPath,
		"-archive=false",
		// CPU profile has a minimum of 1s
		"-duration=1s",
		"-interval=1s",
	}

	if code := cmd.Run(args); code != 0 {
		t.Fatalf("should exit 0, got code: %d", code)
	}

	profiles := []string{"heap.prof", "profile.prof", "goroutine.prof", "trace.out"}
	for _, v := range profiles {
		matches, err := filepath.Glob(fmt.Sprintf("%s/*r/%s", outputPath, v))
		require.NoError(t, err)
		require.Empty(t, matches)
	}

	errOutput := ui.ErrorWriter.String()
	require.Contains(t, errOutput, "Unable to capture pprof")
}

// newFakeAgent starts an HTTP server that serves /v1/agent/self like an
// agent that does not serve pprof. It returns the address of the server. The
// tests that use it need no real agent, so they are fast.
func newFakeAgent(t *testing.T) string {
	t.Helper()
	self := map[string]map[string]interface{}{
		"Config":      {"Version": "1.16.3"},
		"DebugConfig": {"EnableDebug": false, "ACLsEnabled": false},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/agent/self", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(self); err != nil {
			t.Errorf("encode the agent data: %s", err)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

// TestDebugCommand_Prepare_PprofLast is a regression test. The old code did
// not stop when pprof was the last target and the agent did not serve pprof.
func TestDebugCommand_Prepare_PprofLast(t *testing.T) {
	t.Parallel()

	ui := cli.NewMockUi()
	cmd := New(ui)
	args := []string{
		"-http-addr=" + newFakeAgent(t),
		"-output=" + filepath.Join(t.TempDir(), "debug"),
		"-capture=agent",
		"-capture=pprof",
	}
	require.NoError(t, cmd.flags.Parse(args))
	client, err := cmd.http.APIClient()
	require.NoError(t, err)
	cmd.client = client

	done := make(chan error, 1)
	go func() {
		_, err := cmd.prepare()
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("prepare did not return")
	}

	require.Equal(t, []string{"agent"}, cmd.capture)
	require.Equal(t, 1, strings.Count(ui.ErrorWriter.String(), "Unable to capture pprof"))
}

// TestDebugCommand_Prepare_IntervalMinimum is a regression test. The old
// error message gave the minimum duration as the minimum interval.
func TestDebugCommand_Prepare_IntervalMinimum(t *testing.T) {
	t.Parallel()

	cmd := New(cli.NewMockUi())
	require.NoError(t, cmd.flags.Parse([]string{"-duration=1m", "-interval=1s"}))

	_, err := cmd.prepare()
	testutil.RequireErrorContains(t, err, "interval must be longer than "+debugMinInterval.String())
}

// TestDebugCommand_FileModes is a regression test. The old code wrote the
// files and directories with modes that let other users read them. The data
// can contain the configuration and the logs of the agent.
func TestDebugCommand_FileModes(t *testing.T) {
	t.Parallel()

	ui := cli.NewMockUi()
	cmd := New(ui)
	outputPath := filepath.Join(t.TempDir(), "parent", "debug")
	args := []string{
		"-http-addr=" + newFakeAgent(t),
		"-output=" + outputPath,
		"-capture=agent",
		"-archive=false",
	}

	require.Equal(t, 0, cmd.Run(args), ui.ErrorWriter.String())

	for _, dir := range []string{filepath.Dir(outputPath), outputPath} {
		info, err := os.Stat(dir)
		require.NoError(t, err)
		require.Equal(t, debugDirMode, info.Mode().Perm(), dir)
	}
	for _, name := range []string{"agent.json", "index.json"} {
		info, err := os.Stat(filepath.Join(outputPath, name))
		require.NoError(t, err)
		require.Equal(t, debugFileMode, info.Mode().Perm(), name)
	}
}

// TestDebugCommand_OutputTrailingSlash is a regression test. With a slash at
// the end of -output, the old code wrote the archive into the output
// directory. Then it removed the directory and the archive with it.
func TestDebugCommand_OutputTrailingSlash(t *testing.T) {
	t.Parallel()

	ui := cli.NewMockUi()
	cmd := New(ui)
	outputPath := filepath.Join(t.TempDir(), "debug")
	args := []string{
		"-http-addr=" + newFakeAgent(t),
		"-output=" + outputPath + "/",
		"-capture=agent",
	}

	require.Equal(t, 0, cmd.Run(args), ui.ErrorWriter.String())
	require.Contains(t, ui.OutputWriter.String(), "Saved debug archive: "+outputPath+debugArchiveExtension)

	info, err := os.Stat(outputPath + debugArchiveExtension)
	require.NoError(t, err)
	require.Equal(t, debugFileMode, info.Mode().Perm())

	_, err = os.Stat(outputPath)
	require.ErrorIs(t, err, os.ErrNotExist)
}
