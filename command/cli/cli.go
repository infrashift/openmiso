// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	mcli "github.com/hashicorp/cli"
)

// Ui implements the `hashicorp/cli.Ui` interface. It also gives the io.Writer
// that the UI uses for stdout and stderr.
// TODO: rename to UI to match golang style guide
type Ui interface {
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

func (b *BasicUI) Stdout() io.Writer {
	return b.BasicUi.Writer
}

func (b *BasicUI) Stderr() io.Writer {
	return b.BasicUi.ErrorWriter
}

func (b *BasicUI) HeaderOutput(s string) {
	b.Output(colorize(fmt.Sprintf("==> %s", s), UiColorNone))
}

func (b *BasicUI) ErrorOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" ! %s", s), UiColorRed))
}

func (b *BasicUI) WarnOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" * %s", s), UiColorYellow))
}

func (b *BasicUI) SuccessOutput(s string) {
	b.Output(colorize(fmt.Sprintf(" ✓ %s", s), UiColorGreen))
}

func (b *BasicUI) UnchangedOutput(s string) {
	b.Output(colorize(fmt.Sprintf("  %s", s), UiColorNone))
}

// Command is an alias to reduce the diff. It can be removed at any time.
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
