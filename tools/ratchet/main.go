// SPDX-License-Identifier: MPL-2.0

// Command ratchet reads a SARIF report and keeps only the results on lines
// that changed after a base commit. The lint scripts use it, so that new and
// changed code must obey the rules, and old code can become clean in steps.
//
// Run it as follows:
//
//	ratchet -base 1123b47 -sarif report.sarif [-fail-on error|warning] [-imports .lint-import]
//	ratchet -base 1123b47 -patch [-imports .lint-import] [-clean .lint-clean]
//
// The command reads "git diff -U0" from the base commit to the work tree.
// It also counts each untracked file as fully changed. For each path in the
// -imports file, it counts only the changes after the commit that imported
// the path. With -patch, the command writes the changed lines as a diff for
// "golangci-lint --new-from-patch". Each Go file under a path of the -clean
// file counts as fully changed. It writes one line for
// each kept result. The exit status is 1 when a kept result has the fail-on
// level or a higher level. A result without a location, for example
// an average for a module, does not refer to a line. The command counts it
// but does not keep it. A full scan of a clean path checks those results.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/infrashift/openmiso/tools/internal/assert"
)

// maxDiffLines is the largest number of diff lines that the command reads.
const maxDiffLines = 50_000_000

// maxLineBytes is the largest diff line that the command reads.
const maxLineBytes = 16 * 1024 * 1024

// gitTimeout is the longest time that one git command can run.
const gitTimeout = 5 * time.Minute

// wholeFile is the end line of a span that covers all of a file.
const wholeFile = int(^uint(0) >> 1)

// SARIF result levels that the command reads.
const (
	levelError   = "error"
	levelWarning = "warning"
)

// Exit statuses of the command.
const (
	exitPass  = 0
	exitFail  = 1
	exitUsage = 2
)

// span is a range of lines, from start to end, both included.
type span struct {
	start int
	end   int
}

// changes holds the changed spans of each file, by repository path.
type changes map[string][]span

// sarifLog holds the parts of a SARIF 2.1.0 log that the command reads.
type sarifLog struct {
	Runs []struct {
		Results []sarifResult `json:"results"`
	} `json:"runs"`
}

// sarifResult holds one finding.
type sarifResult struct {
	RuleID  string `json:"ruleId"`
	Level   string `json:"level"`
	Message struct {
		Text string `json:"text"`
	} `json:"message"`
	Locations []struct {
		Physical struct {
			Artifact struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region sarifRegion `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
}

// sarifRegion holds the first line and the last line of a finding.
type sarifRegion struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}

// options holds the command-line options.
type options struct {
	base    string
	report  string
	failOn  string
	imports string
	clean   string
	patch   bool
}

// summary holds the counts that the command writes at the end.
type summary struct {
	input     int
	kept      int
	failing   int
	unchanged int
	unlocated int
}

func main() {
	assert.That(len(os.Args) > 0, "the program name must be in os.Args")
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run does the work of the command and returns the exit status.
func run(args []string, stdout, stderr io.Writer) int {
	assert.That(stdout != nil, "stdout must be set")
	assert.That(stderr != nil, "stderr must be set")
	var out strings.Builder
	status, err := filterReport(args, stderr, &out)
	if err != nil {
		out.Reset()
		fmt.Fprintf(&out, "ratchet: %v\n", err)
		stdout = stderr
		status = exitUsage
	}
	if _, werr := io.WriteString(stdout, out.String()); werr != nil {
		return exitUsage
	}
	return status
}

// filterReport reads the options, the report and the diff. It writes the kept
// results and a summary to out, and returns the exit status.
func filterReport(args []string, stderr io.Writer, out *strings.Builder) (int, error) {
	assert.That(out != nil, "out must be set")
	opts, err := parseOptions(args, stderr)
	if err != nil {
		return exitUsage, err
	}
	assert.That(opts.base != "", "parseOptions must check the necessary flags")
	imports, err := readList(opts.imports)
	if err != nil {
		return exitUsage, err
	}
	changed, err := collectChanges(opts.base, imports)
	if err != nil {
		return exitUsage, err
	}
	if opts.patch {
		return exitPass, writePatch(changed, opts.clean, out)
	}
	data, err := os.ReadFile(opts.report)
	if err != nil {
		return exitUsage, err
	}
	var log sarifLog
	err = json.Unmarshal(data, &log)
	if err != nil {
		return exitUsage, fmt.Errorf("decode %s: %w", opts.report, err)
	}
	sum := filterResults(log, changed, opts.failOn, out)
	assert.That(sum.failing <= sum.kept, "failing results must be kept results")
	fmt.Fprintf(out, "ratchet: %d of %d result(s) on changed lines, %d fail; %d on unchanged lines; %d without a location\n",
		sum.kept, sum.input, sum.failing, sum.unchanged, sum.unlocated)
	if sum.failing > 0 {
		return exitFail, nil
	}
	return exitPass, nil
}

// parseOptions reads the command-line options.
func parseOptions(args []string, stderr io.Writer) (options, error) {
	assert.That(stderr != nil, "stderr must be set")
	var opts options
	fs := flag.NewFlagSet("ratchet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.base, "base", "", "base commit of the ratchet")
	fs.StringVar(&opts.report, "sarif", "", "SARIF report to filter")
	fs.StringVar(&opts.failOn, "fail-on", levelError, "lowest level that fails: error or warning")
	fs.StringVar(&opts.imports, "imports", "", "file that lists the imported paths")
	fs.StringVar(&opts.clean, "clean", "", "file that lists the clean paths (with -patch)")
	fs.BoolVar(&opts.patch, "patch", false, "write the changed lines as a diff")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if opts.base == "" || (opts.report == "" && !opts.patch) {
		return opts, errors.New("-base, and -sarif or -patch, are necessary")
	}
	if strings.HasPrefix(opts.base, "-") {
		return opts, fmt.Errorf("-base must name a commit, not an option: %q", opts.base)
	}
	if opts.failOn != levelError && opts.failOn != levelWarning {
		return opts, fmt.Errorf("-fail-on must be error or warning, not %q", opts.failOn)
	}
	assert.That(fs.Parsed(), "the flags must be parsed")
	return opts, nil
}

// collectChanges finds the changed lines of tracked files and the untracked
// files. For each path in imports, it counts only the changes after the commit
// that imported the path.
func collectChanges(base string, imports []string) (changes, error) {
	assert.That(base != "", "the base commit must be set")
	changed, err := changesSince(base, ":/")
	if err != nil {
		return nil, err
	}
	if err := applyImports(changed, imports); err != nil {
		return nil, err
	}
	assert.That(changed != nil, "the change map must be set")
	return changed, nil
}

// changesSince finds the lines under pathspec that changed after base, and
// counts each untracked file under pathspec as fully changed.
func changesSince(base, pathspec string) (changes, error) {
	assert.That(base != "", "the base commit must be set")
	assert.That(strings.HasPrefix(pathspec, ":/"), "the pathspec must start at the repository root")
	diff, err := gitOutput("diff", "-U0", "--no-color", "--no-ext-diff", "--diff-filter=AMR", base, "--", pathspec)
	if err != nil {
		return nil, err
	}
	changed, err := parseDiff(diff)
	if err != nil {
		return nil, err
	}
	// The scripts run this command in tools/. Without "--full-name" and a
	// root pathspec, git lists only the untracked files in tools/.
	untracked, err := gitOutput("ls-files", "--others", "--exclude-standard", "--full-name", "--", pathspec)
	if err != nil {
		return nil, err
	}
	for _, path := range strings.Split(strings.TrimSpace(string(untracked)), "\n") {
		if path != "" {
			changed[path] = []span{{start: 1, end: wholeFile}}
		}
	}
	return changed, nil
}

// gitOutput runs git with args and returns its standard output.
func gitOutput(args ...string) ([]byte, error) {
	assert.That(len(args) > 0, "git needs a subcommand")
	assert.That(args[0] != "", "the git subcommand must not be empty")
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	// The arguments come from constants and from the -base value, which
	// parseOptions checks. exec.CommandContext does not start a shell.
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // G204: see the comment above.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// parseDiff reads unified diff output with no context lines.
// It returns the added and changed spans of the new version of each file.
func parseDiff(diff []byte) (changes, error) {
	changed := changes{}
	scanner := bufio.NewScanner(bytes.NewReader(diff))
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	file := ""
	lines := 0
	for ; lines < maxDiffLines && scanner.Scan(); lines++ {
		line := scanner.Text()
		if name, ok := strings.CutPrefix(line, "+++ b/"); ok {
			file = name
			continue
		}
		if !strings.HasPrefix(line, "@@ ") || file == "" {
			continue
		}
		s, ok, err := parseHunk(line)
		if err != nil {
			return nil, err
		}
		if ok {
			changed[file] = append(changed[file], s)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	assert.That(lines <= maxDiffLines, "the loop must stop at the line limit")
	assert.That(len(changed) <= lines, "each changed file needs at least one diff line")
	if lines == maxDiffLines {
		return nil, fmt.Errorf("the diff has more than %d lines", maxDiffLines)
	}
	return changed, nil
}

// parseHunk reads a hunk header such as "@@ -10,2 +12,3 @@".
// It returns the span of the new lines. The bool is false when the hunk only
// removes lines.
func parseHunk(header string) (span, bool, error) {
	fields := strings.Fields(header)
	if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
		return span{}, false, fmt.Errorf("bad hunk header %q", header)
	}
	startText, countText, found := strings.Cut(strings.TrimPrefix(fields[2], "+"), ",")
	start, err := strconv.Atoi(startText)
	if err != nil || start < 0 {
		return span{}, false, fmt.Errorf("bad hunk start in %q", header)
	}
	count := 1
	if found {
		count, err = strconv.Atoi(countText)
		if err != nil || count < 0 {
			return span{}, false, fmt.Errorf("bad hunk count in %q", header)
		}
	}
	if count == 0 {
		return span{}, false, nil
	}
	s := span{start: start, end: start + count - 1}
	assert.That(s.end >= s.start, "a span with lines must not end before it starts")
	assert.That(count > 0, "only a hunk with new lines gives a span")
	return s, true, nil
}

// filterResults writes each result on a changed line to out and returns the counts.
func filterResults(log sarifLog, changed changes, failOn string, out *strings.Builder) summary {
	assert.That(out != nil, "out must be set")
	assert.That(failOn == levelError || failOn == levelWarning, "parseOptions must check the fail-on level")
	var sum summary
	for _, r := range log.Runs {
		for _, res := range r.Results {
			sum.input++
			keepResult(res, changed, failOn, out, &sum)
		}
	}
	assert.That(sum.kept+sum.unchanged+sum.unlocated == sum.input, "each result must have one outcome")
	return sum
}

// keepResult counts one result, and writes it to out when it is on a changed line.
func keepResult(res sarifResult, changed changes, failOn string, out *strings.Builder, sum *summary) {
	assert.That(out != nil, "out must be set")
	assert.That(sum != nil, "sum must be set")
	if len(res.Locations) == 0 {
		sum.unlocated++
		return
	}
	loc := res.Locations[0].Physical
	if !touches(changed[loc.Artifact.URI], loc.Region) {
		sum.unchanged++
		return
	}
	sum.kept++
	if res.Level == levelError || (failOn == levelWarning && res.Level == levelWarning) {
		sum.failing++
	}
	fmt.Fprintf(out, "%s:%d: %s: %s: %s\n", loc.Artifact.URI, loc.Region.StartLine, res.Level, res.RuleID, res.Message.Text)
}

// touches reports whether the region shares a line with one of the spans.
func touches(spans []span, region sarifRegion) bool {
	end := max(region.EndLine, region.StartLine)
	assert.That(end >= region.StartLine, "the region end must not come before its start")
	for i := 0; i < len(spans); i++ {
		assert.That(spans[i].start <= spans[i].end, "parseHunk must give ordered spans")
		if region.StartLine <= spans[i].end && spans[i].start <= end {
			return true
		}
	}
	return false
}
