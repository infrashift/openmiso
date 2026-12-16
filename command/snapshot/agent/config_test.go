// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const localPath = `backup_destinations: local_storage: [{path: "/backups"}]`

func writeConfig(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

func TestLoadSettings(t *testing.T) {
	t.Parallel()
	want := defaultSettings()
	want.BackupDestinations.LocalStorage = []localStorage{{Path: "/backups"}}
	got, err := loadSettings([]string{writeConfig(t, "a.cue", "snapshot_agent: "+localPath)})
	require.NoError(t, err)
	require.Equal(t, want, got)

	// A directory gives its .cue and .json files, and the files unify.
	dir := t.TempDir()
	for name, text := range map[string]string{
		"a.cue":     "snapshot_agent: {" + localPath + `, snapshot: {interval: "5m", max_failures: 7}}`,
		"b.json":    `{"snapshot_agent": {"snapshot": {"retain": 0, "service": "s", "lock_key": "k", "deregister_after": "0"}}}`,
		"c.txt":     "not a configuration",
		"log.cue":   `snapshot_agent: log: {enable_syslog: true, syslog_facility: "LOCAL1"}`,
		"notes.hcl": "x = 1",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	got, err = loadSettings([]string{dir})
	require.NoError(t, err)
	require.Equal(t, snapshotSettings{
		Interval: 5 * time.Minute, Service: "s", LockKey: "k", MaxFailures: 7,
	}, got.Snapshot)
	require.Equal(t, logSettings{EnableSyslog: true, SyslogFacility: "LOCAL1"}, got.Log)

	// Two files with different values are a conflict.
	_, err = loadSettings([]string{dir, writeConfig(t, "d.cue", "snapshot_agent: snapshot: retain: 5")})
	require.ErrorContains(t, err, "conflicting values")
}

func TestLoadSettings_Errors(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"": "local_storage",
		"snapshot_agent: backup_destinations: local_storage: [{}]":                                              "local_storage",
		`snapshot_agent: backup_destinations: local_storage: [{path: "a"}, {path: "b"}]`:                        "local_storage",
		`snapshot_agent: backup_destinations: aws_storage: [{s3_bucket: "b"}]`:                                  "aws_storage",
		"snapshot_agent: {" + localPath + `, snapshot: interval: "5s"}`:                                         "snapshot.interval",
		"snapshot_agent: {" + localPath + `, snapshot: interval: "-1h"}`:                                        "snapshot.interval",
		"snapshot_agent: {" + localPath + `, snapshot: interval: "often"}`:                                      "invalid duration",
		"snapshot_agent: {" + localPath + `, snapshot: {retain: -1, max_failures: 0, deregister_after: "-1s"}}`: "snapshot.retain",
		"snapshot_agent: {" + localPath + `, snapshot: {service: "", lock_key: ""}}`:                            "snapshot.lock_key",
		"snapshot_agent: {" + localPath + `, snapshot: retains: 3}`:                                             "retains",
		"snapshot_agent: {" + localPath + `}, server: true`:                                                     "server",
		"snapshot_agent: {": "CUE or JSON",
	} {
		_, err := loadSettings([]string{writeConfig(t, "a.cue", text)})
		require.ErrorContains(t, err, want, text)
	}
	_, err := loadSettings(nil)
	require.ErrorContains(t, err, "-config")
	_, err = loadSettings([]string{t.TempDir()})
	require.ErrorContains(t, err, "-config")
	_, err = loadSettings([]string{"/does/not/exist.cue"})
	require.ErrorIs(t, err, os.ErrNotExist)
}
