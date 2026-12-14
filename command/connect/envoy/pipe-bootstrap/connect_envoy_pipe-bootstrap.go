// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package pipebootstrap holds the internal "miso connect envoy
// pipe-bootstrap" command. The command writes the Envoy bootstrap from STDIN
// to a named pipe.
package pipebootstrap

import (
	"bytes"
	"flag"
	"os"
	"time"

	"github.com/hashicorp/cli"

	"github.com/infrashift/openmiso/command/flags"
)

// lifetime is the maximum time that the command runs.
const lifetime = 10 * time.Second

// New returns the "miso connect envoy pipe-bootstrap" command. It writes to
// ui.
func New(ui cli.Ui) *cmd {
	c := &cmd{UI: ui}
	c.init()
	return c
}

type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	help  string
}

func (c *cmd) init() {
	c.help = flags.Usage(help, c.flags)
}

// Run reads the bootstrap from STDIN and writes it to the named pipe. The
// path of the pipe is the only positional argument.
func (c *cmd) Run(args []string) int {
	if len(args) != 1 {
		c.UI.Error("Expecting named pipe path as argument")
		return 1
	}

	// The command must stop soon. When Envoy does not start, the command
	// exits after a time limit. So no zombie children collect.
	time.AfterFunc(lifetime, func() {
		// Remove the pipe before the exit.
		_ = os.RemoveAll(args[0]) //nolint:errcheck // the process exits next with a failure code. semscope: allow(NASA-P10-07) the process exits next with a failure code.
		os.Exit(99)
	})

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(os.Stdin); err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	if err := writePipe(args[0], &buf); err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	// Use Warn to write to stderr, because all logs must go to stderr.
	c.UI.Warn("Bootstrap sent, unlinking named pipe")

	// Remove the named pipe now. Envoy possibly did not read it yet. But the
	// write above blocks until there is a reader. So Envoy has opened the
	// pipe and has its file descriptor.
	if err := os.RemoveAll(args[0]); err != nil {
		c.UI.Error(err.Error())
		return 1
	}

	return 0
}

// writePipe writes buf to the named pipe at path.
func writePipe(path string, buf *bytes.Buffer) error {
	// Use WRONLY here. The open call blocks until there is a reader (Envoy).
	// With RDWR, the command is also a reader. Then it sends the data to
	// itself, as the first and only reader.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // G304: the parent command gives the path of the pipe that it made.
	if err != nil {
		return err
	}

	if _, writeErr := buf.WriteTo(f); writeErr != nil {
		_ = f.Close() //nolint:errcheck // the write error is the important error. semscope: allow(NASA-P10-07) the write error is the important error.
		return writeErr
	}

	return f.Close()
}

// Synopsis returns the one-line description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

const (
	synopsis = "Internal shim for delivering Envoy bootstrap without writing to file system"
	help     = `
Usage: should only be used internally by miso connect envoy
`
)
