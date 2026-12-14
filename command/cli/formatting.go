// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cli

import (
	"github.com/fatih/color"
)

// The colors of the output lines. None of them is bold.
const (
	colorNone   color.Attribute = -1
	colorRed                    = color.FgHiRed
	colorGreen                  = color.FgHiGreen
	colorYellow                 = color.FgHiYellow
)

// colorize returns message in the color c. For colorNone, it returns message
// with no change.
func colorize(message string, c color.Attribute) string {
	if c == colorNone {
		return message
	}
	return color.New(c).SprintFunc()(message)
}

// Table holds the headers and the rows that UI.Table writes as a table.
type Table struct {
	Headers []string
	Rows    [][]string
}

// NewTable returns a new Table with the headers headers.
func NewTable(headers ...string) *Table {
	return &Table{
		Headers: headers,
	}
}

// AddRow adds a row to the table.
func (t *Table) AddRow(cols ...string) {
	t.Rows = append(t.Rows, cols)
}
