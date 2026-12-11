// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/infrashift/openmiso/tools/internal/assert"
)

// maxListEntries is the largest number of entries that a list file, such as
// .lint-import or .lint-clean, can have.
const maxListEntries = 1000

// readList reads a list file with one repository path on each line. The
// function ignores empty lines and lines that start with "#". A list file
// that does not exist gives an empty list.
func readList(file string) ([]string, error) {
	assert.That(maxListEntries > 0, "the entry limit must be positive")
	if file == "" {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for n := 0; scanner.Scan(); n++ {
		if n >= maxListEntries {
			return nil, fmt.Errorf("%s has more than %d lines", file, maxListEntries)
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := checkRepoPath(line); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		paths = append(paths, strings.TrimSuffix(line, "/"))
	}
	assert.That(len(paths) <= maxListEntries, "the loop must stop at the entry limit")
	return paths, scanner.Err()
}

// checkRepoPath returns an error for a path that is not a plain relative
// repository path.
func checkRepoPath(p string) error {
	assert.That(p == strings.TrimSpace(p), "readList must trim the path")
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-") || strings.Contains(p, "..") {
		return fmt.Errorf("bad repository path %q", p)
	}
	assert.That(p != "", "an empty line must not reach checkRepoPath")
	return nil
}

// underPath reports whether file is the path p or is in the directory p.
func underPath(file, p string) bool {
	assert.That(p != "", "the path must be set")
	assert.That(!strings.HasSuffix(p, "/"), "readList must remove a final slash")
	return file == p || strings.HasPrefix(file, p+"/")
}

// importCommit returns the oldest commit of HEAD that added a file under the
// path p. It returns "" when no commit added a file under p.
func importCommit(p string) (string, error) {
	assert.That(p != "", "the import path must be set")
	out, err := gitOutput("log", "--diff-filter=A", "--reverse", "--format=%H", "--", ":/"+p)
	if err != nil {
		return "", err
	}
	first := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	assert.That(!strings.Contains(first, "\n"), "the result must be one commit")
	return first, nil
}

// applyImports replaces the changes under each imported path with the changes
// after its import commit. Before the import commit exists, no line under the
// path counts as changed.
func applyImports(changed changes, imports []string) error {
	assert.That(changed != nil, "the change map must be set")
	assert.That(len(imports) <= maxListEntries, "readList must limit the imports")
	for _, p := range imports {
		for file := range changed {
			if underPath(file, p) {
				delete(changed, file)
			}
		}
		commit, err := importCommit(p)
		if err != nil {
			return err
		}
		if commit == "" {
			continue
		}
		after, err := changesSince(commit, ":/"+p)
		if err != nil {
			return err
		}
		for file, spans := range after {
			changed[file] = spans
		}
	}
	return nil
}
