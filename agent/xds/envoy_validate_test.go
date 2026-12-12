// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// envoyValidateSkip lists the golden cases that the real Envoy rejects
// because of the test input only. OpenMiso does not make these resources
// from a configuration that it accepts.
var envoyValidateSkip = map[string]string{
	"connect-proxy-with-peered-upstreams":      "two upstreams use one local port; registration rejects this",
	"local-mesh-gateway-with-peered-upstreams": "two upstreams use one local port; registration rejects this",
	"custom-public-listener-http":              "the custom listener of the test has no stat_prefix",
	"custom-public-listener-http-2":            "the custom listener of the test has no stat_prefix",
	"custom-trace-listener":                    "the tracer of the test names a cluster that is not in the snapshot",
}

// TestGoldenEnvoyValidate loads the latest cluster and listener golden files
// into a static bootstrap and runs `envoy --mode validate` on it. The test
// runs only when an `envoy` binary is on the PATH.
func TestGoldenEnvoyValidate(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	envoy, err := exec.LookPath("envoy")
	if err != nil {
		t.Skip("no envoy binary on the PATH")
	}

	certs := loadValidateCerts(t)
	names := goldenCaseNames(t)
	require.NotEmpty(t, names)

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if reason, ok := envoyValidateSkip[name]; ok {
				t.Skip(reason)
			}
			t.Parallel()
			clusters := loadGoldenResources(t, filepath.Join("testdata", "clusters", name+".latest.golden"))
			listeners := loadGoldenResources(t, filepath.Join("testdata", "listeners", name+".latest.golden"))
			if len(clusters) == 0 && len(listeners) == 0 {
				t.Skip("the case has no resources")
			}
			boot := validateBootstrap(t, clusters, listeners)
			replaceTLSData(boot, certs)

			raw, err := json.Marshal(boot)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "bootstrap.json")
			require.NoError(t, os.WriteFile(path, raw, 0o600))

			out, err := exec.CommandContext(t.Context(), envoy, "--mode", "validate", "-c", path, //nolint:gosec // G204: the test finds the Envoy binary on the PATH.
				"-l", "error", "--disable-hot-restart").CombinedOutput()
			require.NoError(t, err, "envoy rejects the golden resources:\n%s", out)
		})
	}
}

// goldenCaseNames returns the names of the cases that have a latest cluster
// or listener golden file.
func goldenCaseNames(t *testing.T) []string {
	t.Helper()
	seen := map[string]struct{}{}
	for _, dir := range []string{"clusters", "listeners"} {
		files, err := filepath.Glob(filepath.Join("testdata", dir, "*.latest.golden"))
		require.NoError(t, err)
		for _, f := range files {
			seen[strings.TrimSuffix(filepath.Base(f), ".latest.golden")] = struct{}{}
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// loadGoldenResources reads the resources of one golden file. If the file
// does not exist, the function returns no resources.
func loadGoldenResources(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path comes from the test data directory.
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var doc struct {
		Resources []map[string]any `json:"resources"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, r := range doc.Resources {
		delete(r, "@type")
	}
	return doc.Resources
}

var clusterRefPattern = regexp.MustCompile(`"cluster":"([^"]+)"`)

// validateBootstrap puts the resources into a static bootstrap. A route can
// name a cluster that the case keeps in another file. Each cluster that is not
// in the case gets a stub.
func validateBootstrap(t *testing.T, clusters, listeners []map[string]any) map[string]any {
	t.Helper()
	have := map[string]struct{}{}
	all := make([]map[string]any, 0, len(clusters)+1)
	for _, c := range clusters {
		if n, ok := c["name"].(string); ok {
			have[n] = struct{}{}
		}
		all = append(all, c)
	}
	raw, err := json.Marshal(listeners)
	require.NoError(t, err)
	for _, m := range clusterRefPattern.FindAllStringSubmatch(string(raw), -1) {
		if _, ok := have[m[1]]; ok {
			continue
		}
		have[m[1]] = struct{}{}
		all = append(all, map[string]any{"name": m[1], "type": "STATIC", "connect_timeout": "1s"})
	}
	if listeners == nil {
		listeners = []map[string]any{}
	}
	return map[string]any{
		"node":             map[string]any{"id": "validate", "cluster": "validate"},
		"static_resources": map[string]any{"clusters": all, "listeners": listeners},
	}
}

// loadValidateCerts reads a real CA, certificate and key. The golden files
// hold short test values that Envoy cannot parse.
func loadValidateCerts(t *testing.T) map[string]string {
	t.Helper()
	dir := filepath.Join("..", "..", "test", "client_certs")
	certs := map[string]string{}
	for key, file := range map[string]string{
		"trustedCa":        "rootca.crt",
		"certificateChain": "server.crt",
		"privateKey":       "server.key",
	} {
		raw, err := os.ReadFile(filepath.Join(dir, file)) //nolint:gosec // G304: the path comes from the test data directory.
		require.NoError(t, err)
		certs[key] = string(raw)
	}
	return certs
}

// replaceTLSData puts the real certificate data in each TLS data source of
// the bootstrap. The walk uses a stack and not recursion.
func replaceTLSData(root any, certs map[string]string) {
	stack := []any{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v := n.(type) {
		case map[string]any:
			for k, child := range v {
				if pem, ok := certs[k]; ok {
					if src, isMap := child.(map[string]any); isMap && (src["inlineString"] != nil || src["filename"] != nil) {
						v[k] = map[string]any{"inlineString": pem}
						continue
					}
				}
				stack = append(stack, child)
			}
		case []any:
			stack = append(stack, v...)
		case []map[string]any:
			for _, child := range v {
				stack = append(stack, child)
			}
		}
	}
}
