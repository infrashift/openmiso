// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package inspect contains the "miso snapshot inspect" command. The command
// reads a snapshot file and shows a summary of the data in it.
package inspect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
)

// The output formats of the command.
const (
	// PrettyFormat shows the stats as a table.
	PrettyFormat string = "pretty"
	// JSONFormat shows the stats as JSON.
	JSONFormat string = "json"
)

// Formatter makes the output text from the stats of a snapshot.
type Formatter interface {
	Format(*OutputFormat) (string, error)
}

// GetSupportedFormats returns the names of the output formats.
func GetSupportedFormats() []string {
	return []string{PrettyFormat, JSONFormat}
}

type prettyFormatter struct{}

func newPrettyFormatter() Formatter {
	return &prettyFormatter{}
}

// NewFormatter returns the formatter for the format name. It returns an
// error for an unknown name.
func NewFormatter(format string) (Formatter, error) {
	switch format {
	case PrettyFormat:
		return newPrettyFormatter(), nil
	case JSONFormat:
		return newJSONFormatter(), nil
	default:
		return nil, fmt.Errorf("unknown format: %s", format)
	}
}

// errWriter writes formatted text to w. It keeps the first write error and
// skips all writes after that error.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) printf(format string, a ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprintf(e.w, format, a...)
}

func (e *errWriter) println(a ...any) {
	if e.err != nil {
		return
	}
	_, e.err = fmt.Fprintln(e.w, a...)
}

// Format makes a table from the stats.
func (*prettyFormatter) Format(info *OutputFormat) (string, error) {
	var b bytes.Buffer
	tw := tabwriter.NewWriter(&b, 8, 8, 6, ' ', 0)
	ew := &errWriter{w: tw}

	ew.printf(" ID\t%s", info.Meta.ID)
	ew.printf("\n Size\t%d", info.Meta.Size)
	ew.printf("\n Index\t%d", info.Meta.Index)
	ew.printf("\n Term\t%d", info.Meta.Term)
	ew.printf("\n Version\t%d", info.Meta.Version)
	ew.printf("\n")
	ew.println("\n Type\tCount\tSize")
	writeRows(ew, info.Stats, info.TotalSize)

	if info.StatsKV != nil {
		ew.printf("\n")
		ew.println("\n Key Name\tCount\tSize")
		writeRows(ew, info.StatsKV, info.TotalSizeKV)
	}

	if ew.err != nil {
		return b.String(), ew.err
	}
	if err := tw.Flush(); err != nil {
		return b.String(), err
	}

	return b.String(), nil
}

// writeRows writes one row for each stat, and a total row after them.
func writeRows(ew *errWriter, stats []typeStats, total int) {
	ew.printf(" %s\t%s\t%s", "----", "----", "----")
	// Write one row for each type.
	for _, s := range stats {
		ew.printf("\n %s\t%d\t%s", s.Name, s.Count, ByteSize(unsignedSize(s.Sum)))
	}
	ew.printf("\n %s\t%s\t%s", "----", "----", "----")
	ew.printf("\n Total\t\t%s", ByteSize(unsignedSize(total)))
}

// unsignedSize returns the size as an unsigned value. A size is a count of
// bytes and is never negative. The function returns 0 for a negative value.
func unsignedSize(size int) uint64 {
	if size < 0 {
		return 0
	}
	return uint64(size)
}

type jsonFormatter struct{}

func newJSONFormatter() Formatter {
	return &jsonFormatter{}
}

// Format makes JSON text from the stats.
func (*jsonFormatter) Format(info *OutputFormat) (string, error) {
	b, err := json.MarshalIndent(info, "", "   ")
	if err != nil {
		return "", fmt.Errorf("Failed to marshal original snapshot stats: %w", err) //nolint:staticcheck // ST1005: the command writes this text as its error line.
	}
	return string(b), nil
}

// The size units of ByteSize.
const (
	// BYTE is one byte.
	BYTE = 1 << (10 * iota)
	// KILOBYTE is 1024 bytes.
	KILOBYTE
	// MEGABYTE is 1024 kilobytes.
	MEGABYTE
	// GIGABYTE is 1024 megabytes.
	GIGABYTE
	// TERABYTE is 1024 gigabytes.
	TERABYTE
)

// ByteSize returns the size as text with a unit, for example "1.5KB". It
// shows one decimal place and removes a ".0" suffix.
func ByteSize(size uint64) string {
	unit := ""
	value := float64(size)

	switch {
	case size >= TERABYTE:
		unit = "TB"
		value /= TERABYTE
	case size >= GIGABYTE:
		unit = "GB"
		value /= GIGABYTE
	case size >= MEGABYTE:
		unit = "MB"
		value /= MEGABYTE
	case size >= KILOBYTE:
		unit = "KB"
		value /= KILOBYTE
	case size >= BYTE:
		unit = "B"
	case size == 0:
		return "0"
	}

	result := strconv.FormatFloat(value, 'f', 1, 64)
	result = strings.TrimSuffix(result, ".0")
	return result + unit
}
