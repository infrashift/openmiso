// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"os"
	"testing"
	"time"

	"github.com/infrashift/openmiso/agent/audit"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/stretchr/testify/require"
)

var testRuntimeConfigSanitizeExpectedFilename = "TestRuntimeConfig_Sanitize.golden"

func entFullRuntimeConfig(rt *RuntimeConfig) {
	rt.AuditSinks = []audit.SinkConfig{{
		Name: "n8Wq2xVd", Path: "Jx0pR7aT", Mode: 0o640,
		RotateBytes: 25165824, RotateDuration: 24 * time.Hour, RotateMaxFiles: 15,
	}}
}

var enterpriseReadReplicaWarnings = []string{enterpriseConfigKeyError{key: "read_replica (or the deprecated non_voting_server)"}.Error()}

var enterpriseConfigKeyWarnings = []string{
	enterpriseConfigKeyError{key: "license_path"}.Error(),
	enterpriseConfigKeyError{key: "read_replica (or the deprecated non_voting_server)"}.Error(),
	enterpriseConfigKeyError{key: "autopilot.redundancy_zone_tag"}.Error(),
	enterpriseConfigKeyError{key: "autopilot.upgrade_version_tag"}.Error(),
	enterpriseConfigKeyError{key: "autopilot.disable_upgrade_migration"}.Error(),
	enterpriseConfigKeyError{key: "dns_config.prefer_namespace"}.Error(),
	enterpriseConfigKeyError{key: "acl.msp_disable_bootstrap"}.Error(),
	enterpriseConfigKeyError{key: "acl.tokens.managed_service_provider"}.Error(),
	enterpriseConfigKeyError{key: "audit.rpc_enabled"}.Error(),
	enterpriseConfigKeyError{key: "reporting.license.enabled"}.Error(),
}

// CE-only equivalent of TestConfigFlagsAndEdgecases
// used for flags validated in ent-only code
func TestLoad_IntegrationWithFlags_CE(t *testing.T) {
	dataDir := testutil.TempDir(t, "consul")
	defer os.RemoveAll(dataDir)

	tests := []testCase{
		{
			desc: "partition config on a client",
			cue: []string{`
				server:    false
				partition: "foo"
			`},
			expected: func(rt *RuntimeConfig) {
				rt.DataDir = dataDir
				rt.ServerMode = false
				rt.Partition = "foo"
				rt.AutoConfig.Authorizer.AuthMethod.Partition = "foo"
			},
		},
		{
			desc: "default partition config on a client",
			cue: []string{`
				server:    false
				partition: "Default"
			`},
			expected: func(rt *RuntimeConfig) {
				rt.DataDir = dataDir
				rt.ServerMode = false
			},
		},
		{
			desc: "partition config with a name that is not valid",
			cue: []string{`
				server:    false
				partition: "-foo"
			`},
			expectedErr: `partition: invalid partition name "-foo"`,
		},
		{
			desc: "partition config on a server",
			cue: []string{`
				server:    true
				partition: "foo"
			`},
			expectedErr: `partition: a server is always in the default partition, not in the partition "foo"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.desc, tc.run(dataDir))
	}
}

func TestLoad_ReportingConfig(t *testing.T) {
	dir := testutil.TempDir(t, t.Name())

	t.Run("load from JSON defaults to false", func(t *testing.T) {
		content := `{
			"reporting": {}
		}`

		opts := LoadOpts{
			Defaults: []Source{LiteralSource{Name: "test", Config: Config{
				DataDir: &dir,
			}}},
			Overrides: []Source{
				FileSource{
					Name:   "reporting.json",
					Format: "json",
					Data:   content,
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)
		require.NoError(t, err)
		require.Len(t, result.Warnings, 0)
		require.Equal(t, false, result.RuntimeConfig.Reporting.License.Enabled)
	})

	t.Run("load from CUE defaults to false", func(t *testing.T) {
		content := `
			reporting: {}
		`

		opts := LoadOpts{
			Defaults: []Source{LiteralSource{Name: "test", Config: Config{
				DataDir: &dir,
			}}},
			Overrides: []Source{
				FileSource{
					Name:   "reporting.cue",
					Format: "cue",
					Data:   content,
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)
		require.NoError(t, err)
		require.Len(t, result.Warnings, 0)
		require.Equal(t, false, result.RuntimeConfig.Reporting.License.Enabled)
	})

	t.Run("with value set returns warning and defaults to false", func(t *testing.T) {
		content := `
			reporting: license: enabled: true
		`

		opts := LoadOpts{
			Defaults: []Source{LiteralSource{Name: "test", Config: Config{
				DataDir: &dir,
			}}},
			Overrides: []Source{
				FileSource{
					Name:   "reporting.cue",
					Format: "cue",
					Data:   content,
				},
			},
		}
		patchLoadOptsShims(&opts)
		result, err := Load(opts)
		require.NoError(t, err)
		require.Len(t, result.Warnings, 1)
		require.Contains(t, result.Warnings[0], "\"reporting.license.enabled\" is not supported yet and has no effect")
		require.Equal(t, false, result.RuntimeConfig.Reporting.License.Enabled)
	})
}

func TestLoad_ServiceNamespace(t *testing.T) {
	dir := testutil.TempDir(t, t.Name())
	load := func(content string) (LoadResult, error) {
		opts := LoadOpts{
			Defaults:  []Source{LiteralSource{Name: "test", Config: Config{DataDir: &dir}}},
			Overrides: []Source{FileSource{Name: "services.cue", Format: "cue", Data: content}},
		}
		patchLoadOptsShims(&opts)
		return Load(opts)
	}

	result, err := load(`
		services: web: {name: "web", port: 80, namespace: "Team-A"}
		checks: disk: {name: "disk", ttl: "10s", namespace: "team-a"}
	`)
	require.NoError(t, err)
	require.Len(t, result.RuntimeConfig.Services, 1)
	require.Equal(t, "team-a", result.RuntimeConfig.Services[0].NamespaceOrEmpty())
	require.Equal(t, "team-a", result.RuntimeConfig.Checks[0].NamespaceOrEmpty())

	_, err = load(`services: web: {name: "web", port: 80, namespace: "bad_name"}`)
	require.ErrorContains(t, err, "invalid namespace name")
}
