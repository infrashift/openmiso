// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestConflicts(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	yes := true
	no := false

	cases := []struct {
		name string
		a, b Config
		want []string
	}{
		{name: "empty", want: nil},
		{
			name: "only one sets a key",
			a:    Config{Datacenter: str("dc1")},
			b:    Config{NodeName: str("n1")},
		},
		{
			name: "equal values",
			a:    Config{Datacenter: str("dc1")},
			b:    Config{Datacenter: str("dc1")},
		},
		{
			name: "different values",
			a:    Config{Datacenter: str("dc1"), NodeName: str("n1")},
			b:    Config{Datacenter: str("dc2"), NodeName: str("n2")},
			want: []string{"datacenter", "node_name"},
		},
		{
			name: "a nested key",
			a:    Config{ACL: ACL{Enabled: &yes}},
			b:    Config{ACL: ACL{Enabled: &no}},
			want: []string{"acl.enabled"},
		},
		{
			name: "lists",
			a:    Config{RetryJoinLAN: []string{"a"}},
			b:    Config{RetryJoinLAN: []string{"b"}},
			want: []string{"retry_join"},
		},
		{
			name: "a map item in both",
			a:    Config{Services: map[string]ServiceDefinition{"web": {Port: num(80)}, "db": {Port: num(5432)}}},
			b:    Config{Services: map[string]ServiceDefinition{"web": {Port: num(81)}}},
			want: []string{"services[web].port"},
		},
		{
			name: "the secrets that no file sets",
			a:    Config{Secrets: Secrets{AgentToken: str("a")}},
			b:    Config{Secrets: Secrets{AgentToken: str("b")}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := conflicts(&tc.a, &tc.b)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestSecretConflicts(t *testing.T) {
	str := func(s string) *string { return &s }
	auto := Config{Secrets: Secrets{AgentToken: str("a"), EncryptKey: str("k")}}
	user := Config{EncryptKeyFile: str("/secret/gossip"), ACL: ACL{Tokens: Tokens{DefaultFile: str("/secret/default")}}}
	require.Equal(t, []string{"encrypt_file"}, secretConflicts(&auto, &user))
}

func TestLoad_AutoConfigConflict(t *testing.T) {
	str := func(s string) *string { return &s }
	load := func(t *testing.T, auto Config, cue string) error {
		t.Helper()
		_, err := Load(LoadOpts{
			DefaultConfig: LiteralSource{Name: "auto-config", Config: auto},
			CUE:           []string{`data_dir: "` + testutil.TempDir(t, "data") + `"`, `bind_addr: "127.0.0.1"`, cue},
		})
		return err
	}

	t.Run("a different value", func(t *testing.T) {
		err := load(t, Config{NodeName: str("a")}, `node_name: "b"`)
		require.ErrorContains(t, err, "auto-config and the configuration files give different values to: node_name")
	})
	t.Run("the same value", func(t *testing.T) {
		require.NoError(t, load(t, Config{NodeName: str("a")}, `node_name: "a"`))
	})
	t.Run("a secret that both give", func(t *testing.T) {
		auto := Config{Secrets: Secrets{AgentToken: str("x")}}
		err := load(t, auto, `acl: tokens: agent_file: "`+testutil.SecretFile(t, "y")+`"`)
		require.ErrorContains(t, err, "auto-config and the configuration files give different values to: acl.tokens.agent_file")
	})
}

// TestLoad_ReloadIsStable checks that a second load of the same files and tags
// gives the same configuration. A reload (SIGHUP) loads with the same options
// as the start (ADR-0008).
func TestLoad_ReloadIsStable(t *testing.T) {
	dir := testutil.TempDir(t, "config")
	file := filepath.Join(dir, "agent.cue")
	data := `
		data_dir:   "` + filepath.Join(dir, "data") + `"
		datacenter: string @tag(dc)
		node_name:  "n1"
		bind_addr:  "127.0.0.1"
		services: web: port: 80
	`
	require.NoError(t, os.WriteFile(file, []byte(data), 0o600))
	opts := LoadOpts{ConfigFiles: []string{file}, Tags: []string{"dc=east"}}

	first, err := Load(opts)
	require.NoError(t, err)
	second, err := Load(opts)
	require.NoError(t, err)
	require.Equal(t, "east", first.RuntimeConfig.Datacenter)
	require.Equal(t, first.RuntimeConfig, second.RuntimeConfig)
}
