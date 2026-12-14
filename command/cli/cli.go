// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package cli contains the UI of the commands. The UI adds tables, colors
// and the output writers to `hashicorp/cli`.
package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	mcli "github.com/hashicorp/cli"
)

// UI implements the `hashicorp/cli.Ui` interface. It also gives the io.Writer
// that the UI uses for stdout and stderr.
type UI interface {
	mcli.Ui
	Stdout() io.Writer
	Stderr() io.Writer
	ErrorOutput(string)
	HeaderOutput(string)
	WarnOutput(string)
	SuccessOutput(string)
	UnchangedOutput(string)
	Table(tbl *Table)
}

// BasicUI adds the io.Writer of the UI to `hashicorp/cli.BasicUi`.
type BasicUI struct {
	mcli.BasicUi
}

// Stdout returns the writer of the normal output.
func (b *BasicUI) Stdout() io.Writer {
	return b.Writer
}

// Stderr returns the writer of the error output.
func (b *BasicUI) Stderr() io.Writer {
	return b.ErrorWriter
}

// HeaderOutput writes a header line.
func (b *BasicUI) HeaderOutput(s string) {
	b.Output(colorize(fmt.Sprintf("==> %s", s), colorNone))
}

// ErrorOutput writes an error line in red.
func (b *BasicUI) ErrorOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" ! %s", s), colorRed))
}

// WarnOutput writes a warning line in yellow.
func (b *BasicUI) WarnOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" * %s", s), colorYellow))
}

// SuccessOutput writes a success line in green.
func (b *BasicUI) SuccessOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" ✓ %s", s), colorGreen))
}

// UnchangedOutput writes a line for an item that did not change.
func (b *BasicUI) UnchangedOutput(s string) {
	b.Output(colorize(fmt.Sprintf("  %s", s), colorNone))
}

// Command is an alias of the `hashicorp/cli` command type. It makes the
// changes smaller. A later change can remove it.
type Command mcli.Command

// Table implements UI. It writes the headers and the rows in columns that
// line up.
func (u *BasicUI) Table(tbl *Table) {
	if err := writeTable(u.Stdout(), tbl); err != nil {
		u.Error(fmt.Sprintf("Error writing table: %s", err))
	}
}

// writeTable writes the headers and the rows of tbl to w. Two spaces
// separate the columns.
func writeTable(w io.Writer, tbl *Table) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, strings.Join(tbl.Headers, "\t")); err != nil {
		return err
	}
	for _, row := range tbl.Rows {
		if _, err := fmt.Fprintln(tw, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}
