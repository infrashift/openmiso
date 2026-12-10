// SPDX-License-Identifier: MPL-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testRepo makes a git repository in a temporary directory, changes to it,
// and returns a function that runs git in it.
func testRepo(t *testing.T) (root string, git func(args ...string)) {
	t.Helper()
	root = t.TempDir()
	git = func(args ...string) {
		t.Helper()
		// The arguments are constants of the tests. No shell starts.
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...) //nolint:gosec // G204: see the comment above.
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	t.Chdir(root)
	return root, git
}

// writeFile writes text to the repository path p under root.
func writeFile(t *testing.T, root, p, text string) {
	t.Helper()
	full := filepath.Join(root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestApplyImportsBeforeImportCommit checks that no line of an imported path
// counts as changed before a commit adds the path.
func TestApplyImportsBeforeImportCommit(t *testing.T) {
	root, git := testRepo(t)
	git("commit", "-q", "--allow-empty", "-m", "base")
	writeFile(t, root, "imp/x.go", "a\nb\n")
	writeFile(t, root, "own.go", "a\n")

	got, err := collectChanges("HEAD", []string{"imp"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["imp/x.go"]; ok {
		t.Fatalf("an uncommitted import must not count as changed: %v", got)
	}
	if _, ok := got["own.go"]; !ok {
		t.Fatalf("a file outside the import must count as changed: %v", got)
	}
}

// TestApplyImportsAfterImportCommit checks that only the changes after the
// import commit count under an imported path.
func TestApplyImportsAfterImportCommit(t *testing.T) {
	root, git := testRepo(t)
	git("commit", "-q", "--allow-empty", "-m", "base")
	writeFile(t, root, "imp/x.go", "a\nb\nc\n")
	git("add", "imp/x.go")
	git("commit", "-q", "-m", "import")
	writeFile(t, root, "imp/x.go", "a\nB\nc\n")
	writeFile(t, root, "imp/new.go", "n\n")

	got, err := collectChanges("HEAD~1", []string{"imp"})
	if err != nil {
		t.Fatal(err)
	}
	spans := got["imp/x.go"]
	if len(spans) != 1 || spans[0] != (span{start: 2, end: 2}) {
		t.Fatalf("imp/x.go: got %v, want only line 2", spans)
	}
	if _, ok := got["imp/new.go"]; !ok {
		t.Fatalf("a new file under the import must count as changed: %v", got)
	}
}

// TestReadList checks the list format and the path checks.
func TestReadList(t *testing.T) {
	root, _ := testRepo(t)
	writeFile(t, root, "list", "# comment\n\ndrivers/podman/\nhelper/assert\n")
	got, err := readList(filepath.Join(root, "list"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "drivers/podman,helper/assert" {
		t.Fatalf("got %v", got)
	}
	for _, bad := range []string{"/abs\n", "../up\n", "-flag\n"} {
		writeFile(t, root, "bad", bad)
		if _, err := readList(filepath.Join(root, "bad")); err == nil {
			t.Fatalf("readList accepted %q", bad)
		}
	}
	if got, err := readList(filepath.Join(root, "missing")); err != nil || got != nil {
		t.Fatalf("a missing list must be empty: %v %v", got, err)
	}
}

// TestWritePatch checks the diff for golangci-lint: changed spans, clean
// paths in full, and no files that are not Go files.
func TestWritePatch(t *testing.T) {
	root, _ := testRepo(t)
	writeFile(t, root, "clean/c.go", "1\n2\n3")
	writeFile(t, root, "list", "clean\n")
	changed := changes{
		"a.go":    {{start: 4, end: 5}},
		"note.md": {{start: 1, end: 1}},
	}
	var out strings.Builder
	if err := writePatch(changed, filepath.Join(root, "list"), &out); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"diff --git a/a.go b/a.go", "--- a/a.go", "+++ b/a.go", "@@ -0,0 +4,2 @@", "+", "+",
		"diff --git a/clean/c.go b/clean/c.go", "--- a/clean/c.go", "+++ b/clean/c.go", "@@ -0,0 +1,3 @@", "+", "+", "+",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
