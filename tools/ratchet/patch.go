// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/infrashift/openmiso/tools/internal/assert"
)

// writePatch writes the changed lines of each Go file as a unified diff for
// "golangci-lint --new-from-patch". Each Go file under a path of the clean
// list counts as fully changed. The diff has no line text: golangci-lint
// reads only the file names and the line numbers.
func writePatch(changed changes, cleanFile string, out *strings.Builder) error {
	assert.That(changed != nil, "the change map must be set")
	assert.That(out != nil, "out must be set")
	clean, err := readList(cleanFile)
	if err != nil {
		return err
	}
	for _, p := range clean {
		files, err := filesUnder(p)
		if err != nil {
			return err
		}
		for _, f := range files {
			changed[f] = []span{{start: 1, end: wholeFile}}
		}
	}
	root, err := gitOutput("rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	return writeFileDiffs(changed, strings.TrimSpace(string(root)), out)
}

// filesUnder lists the tracked and untracked files under the path p.
func filesUnder(p string) ([]string, error) {
	assert.That(p != "", "the path must be set")
	tracked, err := gitOutput("ls-files", "--full-name", "--", ":/"+p)
	if err != nil {
		return nil, err
	}
	untracked, err := gitOutput("ls-files", "--others", "--exclude-standard", "--full-name", "--", ":/"+p)
	if err != nil {
		return nil, err
	}
	files := strings.Fields(string(tracked) + "\n" + string(untracked))
	assert.That(files != nil || len(tracked)+len(untracked) == 0, "each listed file must give a name")
	return files, nil
}

// writeFileDiffs writes one diff section for each changed Go file, in name
// order. root is the repository root, for files that changed in full.
func writeFileDiffs(changed changes, root string, out *strings.Builder) error {
	assert.That(root != "", "the repository root must be set")
	files := make([]string, 0, len(changed))
	for f := range changed {
		if strings.HasSuffix(f, ".go") {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	for _, f := range files {
		fmt.Fprintf(out, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", f, f, f, f)
		for _, s := range changed[f] {
			if s.end == wholeFile {
				n, err := countLines(filepath.Join(root, f))
				if err != nil {
					return err
				}
				s.end = n
			}
			writeHunk(s, out)
		}
	}
	assert.That(len(files) <= len(changed), "only changed files are written")
	return nil
}

// writeHunk writes a hunk header and one added line for each line of s.
func writeHunk(s span, out *strings.Builder) {
	assert.That(out != nil, "out must be set")
	if s.end < s.start {
		return
	}
	count := s.end - s.start + 1
	assert.That(count > 0, "a hunk must have lines")
	fmt.Fprintf(out, "@@ -0,0 +%d,%d @@\n", s.start, count)
	out.WriteString(strings.Repeat("+\n", count))
}

// countLines returns the number of lines in the file.
func countLines(file string) (int, error) {
	assert.That(file != "", "the file name must be set")
	data, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	n := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	assert.That(n >= 0, "a line count must not be negative")
	return n, nil
}
