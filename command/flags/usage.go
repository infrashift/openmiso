// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package flags

import (
	"bytes"
	"flag"
	"fmt"
	"strings"

	text "github.com/kr/text"
)

// Usage returns the help text txt with the help of each flag in flags. It
// puts the HTTP API flags and the command flags in two groups.
func Usage(txt string, flags *flag.FlagSet) string {
	u := &Usager{
		Usage: txt,
		Flags: flags,
	}
	return u.String()
}

// Usager makes the help text of a command.
type Usager struct {
	Usage string
	Flags *flag.FlagSet
}

// String returns the help text with the help of each flag.
func (u *Usager) String() string {
	out := new(bytes.Buffer)
	out.WriteString(strings.TrimSpace(u.Usage))
	out.WriteString("\n")
	out.WriteString("\n")

	if u.Flags != nil {
		httpFlags, cmdFlags := splitFlags(u.Flags)
		printFlagSet(out, "HTTP API Options", httpFlags)
		printFlagSet(out, "Command Options", cmdFlags)
	}

	return strings.TrimRight(out.String(), "\n")
}

// splitFlags puts each flag of flags in one of two new flag sets: the HTTP
// API flags or the command flags. A flag set with no flags is nil.
func splitFlags(flags *flag.FlagSet) (httpFlags, cmdFlags *flag.FlagSet) {
	f := &HTTPFlags{}
	clientFlags := f.ClientFlags()
	serverFlags := f.ServerFlags()

	flags.VisitAll(func(f *flag.Flag) {
		target := &cmdFlags
		if contains(clientFlags, f) || contains(serverFlags, f) {
			target = &httpFlags
		}
		if *target == nil {
			*target = flag.NewFlagSet("", flag.ContinueOnError)
		}
		(*target).Var(f.Value, f.Name, f.Usage)
	})
	return httpFlags, cmdFlags
}

// printFlagSet writes the title and the help of each flag in fs. It writes
// nothing if fs is nil.
func printFlagSet(out *bytes.Buffer, title string, fs *flag.FlagSet) {
	if fs == nil {
		return
	}
	printTitle(out, title)
	fs.VisitAll(func(f *flag.Flag) {
		printFlag(out, f)
	})
}

// printTitle writes a title in the same format each time.
func printTitle(w *bytes.Buffer, s string) {
	fmt.Fprintf(w, "%s\n\n", s)
}

// printFlag writes the help of one flag.
func printFlag(w *bytes.Buffer, f *flag.Flag) {
	example, _ := flag.UnquoteUsage(f) // semscope: allow(NASA-P10-07) the second result is the usage text, not an error.
	if example != "" {
		fmt.Fprintf(w, "  -%s=<%s>\n", f.Name, example)
	} else {
		fmt.Fprintf(w, "  -%s\n", f.Name)
	}

	indented := wrapAtLength(f.Usage, 5)
	fmt.Fprintf(w, "%s\n\n", indented)
}

// contains returns true if the flag set fs has a flag with the name of f.
func contains(fs *flag.FlagSet, f *flag.Flag) bool {
	if fs == nil {
		return false
	}

	var in bool
	fs.VisitAll(func(hf *flag.Flag) {
		in = in || f.Name == hf.Name
	})
	return in
}

// maxLineLength is the maximum width of any line.
const maxLineLength int = 72

// wrapAtLength wraps the text s at maxLineLength. pad is the number of
// spaces on the left of each line.
func wrapAtLength(s string, pad int) string {
	wrapped := text.Wrap(s, maxLineLength-pad)
	lines := strings.Split(wrapped, "\n")
	for i, line := range lines {
		lines[i] = strings.Repeat(" ", pad) + line
	}
	return strings.Join(lines, "\n")
}
