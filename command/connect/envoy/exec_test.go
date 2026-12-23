// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecEnvoy(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	cases := []struct {
		Name     string
		Args     []string
		WantArgs []string
	}{
		{
			Name: "default",
			Args: []string{},
			WantArgs: []string{
				"--config-path",
				"{{ got.ConfigPath }}",
				"--disable-hot-restart",
				"--drain-strategy",
				"immediate",
				"--fake-envoy-arg",
			},
		},
		{
			Name: "drain-strategy",
			Args: []string{"--drain-strategy", "gradual"},
			WantArgs: []string{
				"--config-path",
				"{{ got.ConfigPath }}",
				"--disable-hot-restart",
				"--fake-envoy-arg",
				"--drain-strategy",
				"gradual",
			},
		},
		{
			Name: "drain-strategy-equals",
			Args: []string{"--drain-strategy=gradual"},
			WantArgs: []string{
				"--config-path",
				"{{ got.ConfigPath }}",
				"--disable-hot-restart",
				"--fake-envoy-arg",
				"--drain-strategy=gradual",
			},
		},
		{
			Name: "hot-restart-epoch",
			Args: []string{"--restart-epoch", "1"},
			WantArgs: []string{
				"--config-path",
				// Different platforms produce different file descriptors here so we use the
				// value we got back. This is somewhat tautological but we do sanity check
				// that value further below.
				"{{ got.ConfigPath }}",
				// No --disable-hot-restart
				"--fake-envoy-arg",
				"--restart-epoch",
				"1",
			},
		},
		{
			Name: "hot-restart-version",
			Args: []string{"--drain-time-s", "10"},
			WantArgs: []string{
				"--config-path",
				// Different platforms produce different file descriptors here so we use the
				// value we got back. This is somewhat tautological but we do sanity check
				// that value further below.
				"{{ got.ConfigPath }}",
				// No --disable-hot-restart
				"--fake-envoy-arg",
				// Restart epoch defaults to 0 if not given and not disabled.
				"--drain-time-s",
				"10",
			},
		},
		{
			Name: "hot-restart-version",
			Args: []string{"--parent-shutdown-time-s", "20"},
			WantArgs: []string{
				"--config-path",
				// Different platforms produce different file descriptors here so we use the
				// value we got back. This is somewhat tautological but we do sanity check
				// that value further below.
				"{{ got.ConfigPath }}",
				// No --disable-hot-restart
				"--fake-envoy-arg",
				// Restart epoch defaults to 0 if not given and not disabled.
				"--parent-shutdown-time-s",
				"20",
			},
		},
		{
			Name: "hot-restart-version",
			Args: []string{"--hot-restart-version", "foobar1"},
			WantArgs: []string{
				"--config-path",
				// Different platforms produce different file descriptors here so we use the
				// value we got back. This is somewhat tautological but we do sanity check
				// that value further below.
				"{{ got.ConfigPath }}",
				// No --disable-hot-restart
				"--fake-envoy-arg",
				// Restart epoch defaults to 0 if not given and not disabled.
				"--hot-restart-version",
				"foobar1",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			args := append([]string{"exec-fake-envoy"}, tc.Args...)
			cmd := helperProcess(t, args...)

			cmd.Stderr = os.Stderr
			outBytes, err := cmd.Output()
			require.NoError(t, err)

			var got FakeEnvoyExecData
			require.NoError(t, json.Unmarshal(outBytes, &got))

			expectConfigData := fakeEnvoyTestData

			// Put the config path that the test got into the expected args.
			for idx := range tc.WantArgs {
				tc.WantArgs[idx] = strings.Replace(tc.WantArgs[idx],
					"{{ got.ConfigPath }}", got.ConfigPath, 1)
			}

			require.Equal(t, tc.WantArgs, got.Args)
			require.Equal(t, expectConfigData, got.ConfigData)
			// The expected args use the config path. So do a basic check of
			// the config path with a loose pattern.
			require.Regexp(t, `-bootstrap.json$`, got.ConfigPath)
		})
	}
}

func TestExecEnvoyVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	tests := []struct {
		name           string
		cmdOutput      string
		expectedOutput string
	}{
		{
			name:           "actual-version-output-1-24-1",
			cmdOutput:      `envoy  version: 69958e4fe32da561376d8b1d367b5e6942dfba24/1.24.1/Distribution/RELEASE/BoringSSL`,
			expectedOutput: "1.24.1",
		},
		{
			name:           "format-change",
			cmdOutput:      `envoy  version: (69958e4fe32da561376d8b1d367b5e6942dfba24)__(1.24.1)/Distribution/RELEASE/BoringSSL`,
			expectedOutput: "1.24.1",
		},
		{
			name:           "zeroes",
			cmdOutput:      `envoy  version: 69958e4fe32da561376d8b1d367b5e6942dfba24/0.0.0/Distribution/RELEASE/BoringSSL`,
			expectedOutput: "0.0.0",
		},
		{
			name:           "test-multi-digit",
			cmdOutput:      `envoy  version: 69958e4fe32da561376d8b1d367b5e6942dfba24/1246390.9401081.1238495/Distribution/RELEASE/BoringSSL`,
			expectedOutput: "1246390.9401081.1238495",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fe := fakeEnvoy{
				desiredOutput: tc.cmdOutput,
			}
			execCommand = fe.ExecCommand
			// Put back the base exec.Command.
			defer func() { execCommand = exec.Command }()
			version, err := execEnvoyVersion("fake-envoy")

			require.NoError(t, err)

			assert.Equal(t, tc.expectedOutput, version)
		})
	}
}

type fakeEnvoy struct {
	desiredOutput string
}

func (fe fakeEnvoy) ExecCommand(command string, args ...string) *exec.Cmd {
	cs := make([]string, 0, 3+len(args)+1)
	cs = append(cs, "-test.run=TestEnvoyExecHelperProcess", "--", command)
	cs = append(cs, args...)
	// The last argument is the output.
	cs = append(cs, fe.desiredOutput)
	cmd := exec.CommandContext(context.Background(), os.Args[0], cs...) //nolint:gosec // G204: the test runs its own test binary.
	cmd.Env = []string{"GO_WANT_HELPER_PROCESS=1"}
	return cmd
}

func TestEnvoyExecHelperProcess(_ *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}

	output := os.Args[len(os.Args)-1]
	if _, err := fmt.Fprint(os.Stdout, output); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

type FakeEnvoyExecData struct {
	Args       []string `json:"args"`
	ConfigPath string   `json:"configPath"`
	ConfigData string   `json:"configData"`
}

// helperProcessSentinel is the first argument after "--". TestHelperProcess
// runs only when it finds this value.
const helperProcessSentinel = "GO_WANT_HELPER_PROCESS"

// helperProcess returns an *exec.Cmd that runs the TestHelperProcess function
// below. Use it to test interactions between processes. A cleanup of t stops
// the process.
func helperProcess(t *testing.T, s ...string) *exec.Cmd {
	t.Helper()
	cs := make([]string, 0, 3+len(s))
	cs = append(cs, "-test.run=TestHelperProcess", "--", helperProcessSentinel)
	cs = append(cs, s...)

	cmd := exec.CommandContext(t.Context(), os.Args[0], cs...) //nolint:gosec // G204: the test runs its own test binary.
	t.Cleanup(func() {
		p := cmd.Process
		if p == nil {
			return
		}
		if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("cannot stop the helper process: %v", err)
		}
	})

	return cmd
}

const fakeEnvoyTestData = "pahx9eiPoogheb4haeb2abeem1QuireWahtah1Udi5ae4fuD0c"

// TestHelperProcess is not a real test. It is a helper process that the
// tests start with the helperProcess function.
func TestHelperProcess(t *testing.T) {
	args := os.Args
	for len(args) > 0 {
		if args[0] == "--" {
			args = args[1:]
			break
		}

		args = args[1:]
	}

	if len(args) < 2 || args[0] != helperProcessSentinel {
		return
	}

	args = args[1:] // Remove the sentinel value.
	os.Exit(runHelperCommand(t, args[0], args[1:]))
}

// runHelperCommand runs the helper subcommand cmd and returns the exit code.
func runHelperCommand(t *testing.T, cmd string, args []string) int {
	switch cmd {
	case "exec-fake-envoy":
		// This runs the "fake-envoy" subcommand below.
		limitProcessLifetime(2 * time.Minute)

		patchExecArgs(t)
		err := execEnvoy(
			os.Args[0],
			[]string{
				"-test.run=TestHelperProcess",
				"--",
				helperProcessSentinel,
				"fake-envoy",
			},
			append([]string{"--fake-envoy-arg"}, args...),
			[]byte(fakeEnvoyTestData),
		)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fake envoy process failed to exec: %v\n", err)
			return 1
		}
		return 0

	case "fake-envoy":
		// This subcommand writes its arguments and its config. The test
		// examines them after the exec.
		limitProcessLifetime(2 * time.Minute)
		return runFakeEnvoy(args)

	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %q\n", cmd)
		return 2
	}
}

// runFakeEnvoy writes args and the data of the --config-path file to stdout
// as JSON. It returns the exit code.
func runFakeEnvoy(args []string) int {
	data := FakeEnvoyExecData{
		Args: args,
	}

	// Find the value of the --config-path argument.
	var captureNext bool
	for _, arg := range args {
		if arg == "--config-path" {
			captureNext = true
		} else if captureNext {
			data.ConfigPath = arg
			captureNext = false
		}
	}

	if data.ConfigPath == "" {
		fmt.Fprintf(os.Stderr, "did not detect a --config-path argument passed through\n")
		return 1
	}

	d, err := os.ReadFile(data.ConfigPath) //nolint:gosec // G703: the path is the pipe that the test makes.
	if err != nil {
		fmt.Fprintf(os.Stderr, "could not read provided --config-path file %q: %v\n", data.ConfigPath, err)
		return 1
	}
	data.ConfigData = string(d)

	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(&data); err != nil {
		fmt.Fprintf(os.Stderr, "could not dump results to stdout: %v", err)
		return 1
	}
	return 0
}

// limitProcessLifetime starts a timer. The process exits when the duration
// is over. So a test does not leave processes behind.
func limitProcessLifetime(dur time.Duration) {
	time.AfterFunc(dur, func() {
		os.Exit(99)
	})
}

// patchExecArgs replaces execArgs with a function that uses 'go run'. A
// cleanup function of t puts back the original function.
func patchExecArgs(t *testing.T) {
	orig := execArgs
	// 'go run' runs the source from the root of the repository. The path is
	// relative, because `go test` sets the work directory to the directory of
	// the package under test.
	execArgs = func(args ...string) (string, []string, error) {
		args = append([]string{"run", "../../.."}, args...)
		return "go", args, nil
	}
	t.Cleanup(func() {
		execArgs = orig
	})
}

func TestMakeBootstrapPipe_DoesNotBlockOnAFullPipe(t *testing.T) {
	// A named pipe can hold 64k. Use a larger value.
	bootstrap := bytes.Repeat([]byte("a"), 66000)

	patchExecArgs(t)
	pipe, err := makeBootstrapPipe(bootstrap)
	require.NoError(t, err)

	// Read all data from the named pipe. Then the subprocess can exit.
	f, err := os.Open(pipe) //nolint:gosec // G304: the path is the pipe that the test makes.
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })

	var buf bytes.Buffer
	_, err = io.Copy(&buf, f)
	require.NoError(t, err)
	require.Equal(t, bootstrap, buf.Bytes())
}
