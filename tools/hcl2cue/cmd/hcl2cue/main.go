// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Command hcl2cue changes the HCL string literals of Go files to CUE.
//
// Run: hcl2cue -fields Rules,HCL -calls NewTestAgent -arg 1 FILE...
//
// The command writes each changed file in place. It prints each literal that
// it did not change, with the reason. Run gofmt after it.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/infrashift/openmiso/tools/hcl2cue"
)

func main() {
	fields := flag.String("fields", "", "comma-separated struct fields that hold HCL")
	calls := flag.String("calls", "", "comma-separated functions with an HCL argument")
	listKeys := flag.String("listkeys", "", "CUE mode: comma-separated labels whose struct value becomes a list of one struct")
	mapKeys := flag.Bool("mapkeys", false, "CUE mode: change the top-level services and checks to the map form of ADR-0008")
	vars := flag.String("vars", "", "comma-separated variables whose assigned value holds HCL")
	arg := flag.Int("arg", 1, "the index of the HCL argument of the functions in -calls")
	match := flag.String("match", "", "a regular expression: change each string literal that it matches")
	skip := flag.String("skip", "", "a regular expression: do not change a string literal that it matches")
	textRe := flag.String("text", "", "a regular expression for a file that is not Go: its first group selects each HCL text")
	dryRun := flag.Bool("n", false, "print the counts, but do not write the files")
	stdin := flag.Bool("stdin", false, "convert the HCL text of stdin and write the CUE text to stdout")
	flag.Parse()

	if *stdin {
		runStdin(*listKeys, *mapKeys)
		return
	}

	site := hcl2cue.Site{Fields: split(*fields), Calls: split(*calls), ArgIndex: *arg, Vars: split(*vars), ListKeys: split(*listKeys), MapKeys: *mapKeys}
	if *match != "" {
		site.Match = regexp.MustCompile(*match)
	}
	if *skip != "" {
		site.Skip = regexp.MustCompile(*skip)
	}
	var text *regexp.Regexp
	if *textRe != "" {
		text = regexp.MustCompile(*textRe)
	}
	changed, problems := rewriteFiles(flag.Args(), site, text, *dryRun)
	fmt.Printf("changed %d literals, %d not changed\n", changed, problems)
}

// runStdin converts the HCL text of stdin, or changes the CUE text of stdin
// with hcl2cue.ListKeys or hcl2cue.MapKeys, and writes the result to stdout.
func runStdin(listKeys string, mapKeys bool) {
	src, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var out string
	switch {
	case mapKeys:
		out, err = hcl2cue.MapKeys(string(src))
	case listKeys != "":
		out, err = hcl2cue.ListKeys(string(src), split(listKeys))
	default:
		out, err = hcl2cue.Convert(string(src))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(out)
}

// rewriteFiles changes the files names and returns the count of changed
// literals and of problems. text selects the text mode for files that are
// not Go. With dryRun, it writes no file.
func rewriteFiles(names []string, site hcl2cue.Site, text *regexp.Regexp, dryRun bool) (changed, problems int) {
	for _, name := range names {
		src, err := os.ReadFile(name) //nolint:gosec // the operator gives the files
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var res hcl2cue.Result
		if text != nil {
			res = hcl2cue.RewriteText(src, text)
		} else {
			res, err = hcl2cue.Rewrite(name, src, site)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
			os.Exit(1)
		}
		for _, p := range res.Problems {
			fmt.Printf("%s:%d: not changed: %v\n", name, p.Line, firstLine(p.Err.Error()))
		}
		changed += res.Changed
		problems += len(res.Problems)
		if res.Changed > 0 && !dryRun {
			if err := os.WriteFile(name, res.Source, 0o644); err != nil { //nolint:gosec // a source file
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	return changed, problems
}

// split returns the items of a comma-separated list.
func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// firstLine returns the first line of s.
func firstLine(s string) string {
	return strings.SplitN(s, "\n", 2)[0]
}
