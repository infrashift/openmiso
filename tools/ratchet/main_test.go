// SPDX-License-Identifier: MPL-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHunk(t *testing.T) {
	cases := []struct {
		header string
		want   span
		ok     bool
		err    bool
	}{
		{header: "@@ -10,2 +12,3 @@ func x() {", want: span{start: 12, end: 14}, ok: true},
		{header: "@@ -10 +12 @@", want: span{start: 12, end: 12}, ok: true},
		{header: "@@ -10,2 +9,0 @@", ok: false},
		{header: "@@ -1 x @@", err: true},
		{header: "@@ -1 +a,1 @@", err: true},
		{header: "@@ -1 +1,-4 @@", err: true},
	}
	for _, tc := range cases {
		got, ok, err := parseHunk(tc.header)
		if (err != nil) != tc.err {
			t.Fatalf("%q: error %v, want error %v", tc.header, err, tc.err)
		}
		if ok != tc.ok || got != tc.want {
			t.Fatalf("%q: got %+v %v, want %+v %v", tc.header, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseDiff(t *testing.T) {
	diff := strings.Join([]string{
		"diff --git a/a.go b/a.go",
		"--- a/a.go",
		"+++ b/a.go",
		"@@ -3,0 +4,2 @@",
		"+x",
		"+y",
		"@@ -9 +10,0 @@",
		"-z",
		"diff --git a/b.md b/b.md",
		"+++ b/b.md",
		"@@ -1 +1 @@",
	}, "\n")
	got, err := parseDiff([]byte(diff))
	if err != nil {
		t.Fatal(err)
	}
	if len(got["a.go"]) != 1 || got["a.go"][0] != (span{start: 4, end: 5}) {
		t.Fatalf("a.go spans: %+v", got["a.go"])
	}
	if len(got["b.md"]) != 1 || got["b.md"][0] != (span{start: 1, end: 1}) {
		t.Fatalf("b.md spans: %+v", got["b.md"])
	}
}

func TestTouches(t *testing.T) {
	spans := []span{{start: 10, end: 12}, {start: 40, end: 40}}
	cases := []struct {
		region sarifRegion
		want   bool
	}{
		{region: sarifRegion{StartLine: 11}, want: true},
		{region: sarifRegion{StartLine: 1, EndLine: 10}, want: true},
		{region: sarifRegion{StartLine: 13, EndLine: 39}, want: false},
		{region: sarifRegion{StartLine: 30, EndLine: 50}, want: true},
		{region: sarifRegion{StartLine: 41}, want: false},
	}
	for _, tc := range cases {
		if got := touches(spans, tc.region); got != tc.want {
			t.Fatalf("%+v: got %v, want %v", tc.region, got, tc.want)
		}
	}
}

func TestFilterResults(t *testing.T) {
	var log sarifLog
	log.Runs = make([]struct {
		Results []sarifResult `json:"results"`
	}, 1)
	var located, old, warn sarifResult
	located.Level, located.RuleID = "error", "R1"
	located.Locations = make([]struct {
		Physical struct {
			Artifact struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region sarifRegion `json:"region"`
		} `json:"physicalLocation"`
	}, 1)
	located.Locations[0].Physical.Artifact.URI = "a.go"
	located.Locations[0].Physical.Region = sarifRegion{StartLine: 5}
	old = located
	old.Locations = append(old.Locations[:0:0], located.Locations...)
	old.Locations[0].Physical.Region = sarifRegion{StartLine: 90}
	warn = located
	warn.Level = "warning"
	log.Runs[0].Results = []sarifResult{located, old, warn, {Level: "error"}}

	var out strings.Builder
	sum := filterResults(log, changes{"a.go": {{start: 4, end: 6}}}, "error", &out)
	if sum.input != 4 || sum.kept != 2 || sum.failing != 1 || sum.unchanged != 1 || sum.unlocated != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	if !strings.Contains(out.String(), "a.go:5: error: R1") {
		t.Fatalf("output: %q", out.String())
	}
}

func TestParseOptions(t *testing.T) {
	var stderr strings.Builder
	cases := []struct {
		args []string
		err  bool
	}{
		{args: []string{"-base", "1123b47", "-sarif", "r.sarif"}},
		{args: []string{"-base", "1123b47", "-sarif", "r.sarif", "-fail-on", "warning"}},
		{args: []string{"-sarif", "r.sarif"}, err: true},
		{args: []string{"-base", "--output=/tmp/x", "-sarif", "r.sarif"}, err: true},
		{args: []string{"-base", "1123b47", "-sarif", "r.sarif", "-fail-on", "note"}, err: true},
	}
	for _, tc := range cases {
		_, err := parseOptions(tc.args, &stderr)
		if (err != nil) != tc.err {
			t.Fatalf("%v: error %v, want error %v", tc.args, err, tc.err)
		}
	}
}

// TestCollectChangesFromSubdirectory makes sure that the command finds
// untracked files in all of the repository. The scripts run the command in
// tools/, and an untracked file at the root must count as changed.
func TestCollectChangesFromSubdirectory(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		// The arguments are constants of this test. No shell starts.
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...) //nolint:gosec // G204: see the comment above.
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "-q", "--allow-empty", "-m", "base")
	sub := filepath.Join(root, "tools")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(root, "top.md"), filepath.Join(sub, "inner.go")} {
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(sub)

	got, err := collectChanges("HEAD", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"top.md", "tools/inner.go"} {
		if _, ok := got[path]; !ok {
			t.Fatalf("collectChanges did not find the untracked file %q: %v", path, got)
		}
	}
}

// TestFilesUnderSkipsDeletedFiles verifies that filesUnder leaves out a
// tracked file that the work tree deleted, also when git did not stage the
// deletion. Before, the ratchet stopped when it counted the lines of the file.
func TestFilesUnderSkipsDeletedFiles(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		// The arguments are constants of this test. No shell starts.
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...) //nolint:gosec // G204: see the comment above.
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	clean := filepath.Join(root, "clean")
	if err := os.MkdirAll(clean, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keep.go", "gone.go"} {
		if err := os.WriteFile(filepath.Join(clean, name), []byte("package clean\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-q", "-m", "base")
	if err := os.Remove(filepath.Join(clean, "gone.go")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	got, err := filesUnder("clean")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "clean/keep.go" {
		t.Fatalf("filesUnder gave %v, want [clean/keep.go]", got)
	}
}
