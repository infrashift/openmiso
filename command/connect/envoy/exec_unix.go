// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func isHotRestartOption(s string) bool {
	restartOpts := []string{
		"--restart-epoch",
		"--hot-restart-version",
		"--drain-time-s",
		"--parent-shutdown-time-s",
	}
	for _, opt := range restartOpts {
		if s == opt {
			return true
		}
		if strings.HasPrefix(s, opt+"=") {
			return true
		}
	}
	return false
}

func hasHotRestartOption(argSets ...[]string) bool {
	for _, args := range argSets {
		for _, opt := range args {
			if isHotRestartOption(opt) {
				return true
			}
		}
	}
	return false
}

// hasDrainStrategy returns true when one of the arguments sets the drain
// strategy of Envoy.
func hasDrainStrategy(argSets ...[]string) bool {
	const opt = "--drain-strategy"
	for _, args := range argSets {
		for _, arg := range args {
			if arg == opt || strings.HasPrefix(arg, opt+"=") {
				return true
			}
		}
	}
	return false
}

// execArgs returns the command and the arguments that run a subcommand of
// this binary. By default the command is os.Executable, and the arguments do
// not change. The tests replace it with a function that uses 'go run'.
var execArgs = func(args ...string) (string, []string, error) { //nolint:gochecknoglobals // the tests replace the function with one that uses 'go run'. semscope: allow(NASA-P10-06) the tests replace the function with one that uses 'go run'.
	execPath, err := os.Executable()
	if err != nil {
		return "", nil, err
	}

	if strings.HasSuffix(execPath, "/envoy.test") {
		return "", nil, errors.New("set execArgs to use 'go run' instead of doing a self-exec")
	}

	return execPath, args, nil
}

func makeBootstrapPipe(bootstrapJSON []byte) (string, error) {
	pipeFile := filepath.Join(os.TempDir(),
		fmt.Sprintf("envoy-%x-bootstrap.json", time.Now().UnixNano()+int64(os.Getpid())))

	err := syscall.Mkfifo(pipeFile, 0o600)
	if err != nil {
		return pipeFile, err
	}

	binary, args, err := execArgs("connect", "envoy", "pipe-bootstrap", pipeFile)
	if err != nil {
		return pipeFile, err
	}

	// Start the internal pipe-bootstrap subcommand. It writes the bootstrap
	// from STDIN to the named pipe when Envoy opens the pipe. Then it removes
	// the file.
	// The child process must not stop with this process. So its context
	// has no cancel.
	cmd := exec.CommandContext(context.Background(), binary, args...) //nolint:gosec // G204: the binary is this program, and the arguments are fixed.
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return pipeFile, err
	}
	err = cmd.Start()
	if err != nil {
		return pipeFile, err
	}

	// Write the config. Close STDIN also after a write error.
	n, err := stdin.Write(bootstrapJSON)
	closeErr := stdin.Close()
	if err != nil {
		return pipeFile, err
	}
	if n < len(bootstrapJSON) {
		return pipeFile, fmt.Errorf("failed writing bootstrap to child STDIN: wrote %d of %d bytes", n, len(bootstrapJSON))
	}
	if closeErr != nil {
		return pipeFile, closeErr
	}

	// The command does not wait for the child process. The child completes
	// only after Envoy opens the pipe, and Envoy starts after the exec below.
	// The child stays as a zombie until Envoy stops. Then the init process
	// (pid 1) reaps it. Envoy 1.10 and later do not accept /dev/fd/<fd>
	// config paths, so the command uses this pipe.
	return pipeFile, nil
}

func execEnvoy(binary string, prefixArgs, suffixArgs []string, bootstrapJSON []byte) error {
	pipeFile, err := makeBootstrapPipe(bootstrapJSON)
	if err != nil {
		if rmErr := os.RemoveAll(pipeFile); rmErr != nil {
			return errors.Join(err, rmErr)
		}
		return err
	}
	// Do not defer a cleanup. The exec into Envoy below replaces this
	// process, so a deferred function does not run. When all goes well, the
	// child process removes the pipe.

	// By default the command disables hot restart. Then two or more local
	// Envoy instances do not share memory and Unix sockets. When the user
	// sets a hot restart option, such as --restart-epoch, keep hot restart.
	disableHotRestart := !hasHotRestartOption(prefixArgs, suffixArgs)

	// The first argument must be the name of the executable.
	envoyArgs := []string{binary}
	envoyArgs = append(envoyArgs, prefixArgs...)
	envoyArgs = append(envoyArgs, "--config-path", pipeFile)
	if disableHotRestart {
		envoyArgs = append(envoyArgs, "--disable-hot-restart")
		// After an intention changes, an open HTTP connection must not keep
		// its old RBAC filter (ADR-0038). Since Envoy 1.40.0, the default
		// "gradual" keeps it for a random time of up to 10 minutes. Envoy does
		// not accept the option two times, so the value of the user has
		// priority. A hot restart needs the gradual drain.
		if !hasDrainStrategy(prefixArgs, suffixArgs) {
			envoyArgs = append(envoyArgs, "--drain-strategy", "immediate")
		}
	}
	envoyArgs = append(envoyArgs, suffixArgs...)

	// Replace this process with Envoy.
	if err = unix.Exec(binary, envoyArgs, os.Environ()); err != nil {
		return errors.New("Failed to exec envoy: " + err.Error())
	}

	return nil
}
