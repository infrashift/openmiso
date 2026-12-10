// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// The `missing` command reads the test groups in ci/test-core.json.
//
// With one argument, it lists each package of the main module that is in no
// group, and it fails when it finds one. With two arguments, it prints the
// packages of one group in the form that "go test" reads.
//
//	missing ci/test-core.json
//	missing ci/test-core.json GROUP
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/consul/tools/internal/assert"
)

const (
	// argsVerify is the number of arguments of the verify mode.
	argsVerify = 1
	// argsGroup is the number of arguments of the group mode.
	argsGroup = 2
	// recursive is the suffix of a group entry that covers a subtree.
	recursive = "/..."
)

// Manifest maps each test group to its packages. See ci/test-core.json.
type Manifest map[string][]string

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	if err == nil {
		return
	}
	if _, werr := fmt.Fprintf(os.Stderr, "FAIL: %s\n", err); werr != nil {
		os.Exit(2)
	}
	os.Exit(1)
}

// run reads the manifest and runs the mode that the number of arguments
// selects.
func run(args []string, stdout, stderr io.Writer) error {
	assert.That(stdout != nil, "stdout must be set")
	assert.That(stderr != nil, "stderr must be set")
	if len(args) != argsVerify && len(args) != argsGroup {
		return errors.New("usage: missing FILE [GROUP]")
	}
	manifest, err := readManifest(args[0])
	if err != nil {
		return err
	}
	if len(args) == argsGroup {
		return printGroup(manifest, args[1], stdout)
	}
	return verify(manifest, stderr)
}

// readManifest reads and decodes the manifest file at path.
func readManifest(path string) (Manifest, error) {
	assert.That(path != "", "the manifest path must be set")
	data, err := os.ReadFile(path) //nolint:gosec // the path comes from the build files
	if err != nil {
		return nil, err
	}
	m := make(Manifest)
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	assert.That(m != nil, "the manifest must not be nil after a decode")
	return m, nil
}

// verify writes each package that no group covers to w. It returns an error
// when it finds one.
func verify(manifest Manifest, w io.Writer) error {
	assert.That(manifest != nil, "the manifest must be set")
	packages, err := packagesInTree(".")
	if err != nil {
		return err
	}
	missing := make([]string, 0, len(packages))
	for _, pkg := range packages {
		if !manifest.covers(pkg) {
			missing = append(missing, pkg)
		}
	}
	for _, pkg := range missing {
		if _, err := fmt.Fprintf(w, "missing: %s\n", pkg); err != nil {
			return err
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%d package(s) are in no test group", len(missing))
	}
	return nil
}

// printGroup writes the packages of group to w, separated by spaces.
func printGroup(manifest Manifest, group string, w io.Writer) error {
	assert.That(manifest != nil, "the manifest must be set")
	list, ok := manifest[group]
	if !ok {
		return fmt.Errorf("no test group %q", group)
	}
	pkgs := make([]string, 0, len(list))
	for _, p := range list {
		pkgs = append(pkgs, "./"+p)
	}
	_, err := fmt.Fprint(w, strings.Join(pkgs, " "))
	return err
}

// covers returns true if a group of m covers pkg.
func (m Manifest) covers(pkg string) bool {
	for _, list := range m {
		if isCovered(list, pkg) {
			return true
		}
	}
	return false
}

// isCovered returns true if a path in coverage covers pkg.
func isCovered(coverage []string, pkg string) bool {
	for _, p := range coverage {
		if isCoveredOne(p, pkg) {
			return true
		}
	}
	return false
}

// isCoveredOne returns true if p covers pkg.
//
// p is a full path, or a prefix that ends in the recursive "/...".
func isCoveredOne(p, pkg string) bool {
	if p == pkg {
		return true
	}
	prefix, ok := strings.CutSuffix(p, recursive)
	if !ok {
		return false
	}
	return underPath(pkg, prefix)
}

// underPath returns true if pkg is dir or a directory below dir.
func underPath(pkg, dir string) bool {
	return pkg == dir || strings.HasPrefix(pkg, dir+"/")
}

// exemptPaths returns the paths with Go code that need no test group.
func exemptPaths() []string {
	return []string{
		// The main package, and the other Go modules. Each module has its own
		// test task.
		".", "api", "sdk", "envoyextensions", "troubleshoot", "proto-public", "tools", "test",
		// Test helpers.
		"agent/mock", "testrpc",
		// Files that are not Go code of the product.
		"ui", "website", "bench", "build-support", ".tools",
	}
}

// exempt returns true if no test group needs to cover the package dir.
func exempt(dir string) bool {
	for _, e := range exemptPaths() {
		if underPath(dir, e) {
			return true
		}
	}
	return false
}

// packagesInTree returns the sorted directories below root that hold Go
// files and that are not exempt.
func packagesInTree(root string) ([]string, error) {
	seen := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		if dir := filepath.Dir(path); !exempt(dir) {
			seen[dir] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	pkgs := make([]string, 0, len(seen))
	for dir := range seen {
		pkgs = append(pkgs, dir)
	}
	sort.Strings(pkgs)
	return pkgs, nil
}
