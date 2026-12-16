// SPDX-License-Identifier: MPL-2.0

package config

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/audit"
)

func loadAuditConfig(t *testing.T, acls, auditBlock string) (*RuntimeConfig, error) {
	t.Helper()
	source := fmt.Sprintf("data_dir: %q\nbind_addr: \"127.0.0.1\"\nacl: enabled: %s\naudit: %s\n", t.TempDir(), acls, auditBlock)
	result, err := Load(LoadOpts{CUE: []string{source}})
	return result.RuntimeConfig, err
}

func TestLoad_Audit(t *testing.T) {
	rt, err := loadAuditConfig(t, "true", `{enabled: true, sink: {
		"b": {path: "/dev/stdout"}
		"a": {type: "file", format: "json", delivery_guarantee: "best-effort", path: "/var/log/audit.json", mode: "0640", rotate_duration: "24h", rotate_max_files: 3}
	}}`)
	require.NoError(t, err)
	require.Equal(t, []audit.SinkConfig{
		{Name: "a", Path: "/var/log/audit.json", Mode: 0o640, RotateDuration: 24 * time.Hour, RotateMaxFiles: 3},
		{Name: "b", Path: "/dev/stdout", Mode: audit.DefaultMode},
	}, rt.AuditSinks)

	rt, err = loadAuditConfig(t, "false", `{enabled: false, sink: "a": {path: "/x/audit.json"}}`)
	require.NoError(t, err)
	require.Empty(t, rt.AuditSinks, "the audit log is off")
}

func TestLoad_AuditErrors(t *testing.T) {
	for name, tc := range map[string]struct{ acls, sinks, want string }{
		"no ACLs":          {"false", `"a": {path: "/x/a.json", rotate_bytes: 1}`, "acl.enabled"},
		"no sink":          {"true", ``, "no sink"},
		"no path":          {"true", `"a": {rotate_bytes: 1}`, "path is necessary"},
		"a directory":      {"true", `"a": {path: "/x/", rotate_bytes: 1}`, "must have a file name"},
		"no rotation":      {"true", `"a": {path: "/x/a.json"}`, "rotate_duration or rotate_bytes is necessary"},
		"device rotation":  {"true", `"a": {path: "/dev/stdout", rotate_bytes: 1}`, "is a device"},
		"negative":         {"true", `"a": {path: "/x/a.json", rotate_bytes: -1}`, "must not be negative"},
		"other type":       {"true", `"a": {type: "socket", path: "/x/a.json", rotate_bytes: 1}`, `type must be "file"`},
		"other format":     {"true", `"a": {format: "text", path: "/x/a.json", rotate_bytes: 1}`, `format must be "json"`},
		"other guarantee":  {"true", `"a": {delivery_guarantee: "enforced", path: "/x/a.json", rotate_bytes: 1}`, `delivery_guarantee must be "best-effort"`},
		"incorrect mode":   {"true", `"a": {mode: "rw", path: "/x/a.json", rotate_bytes: 1}`, "octal file mode"},
		"incorrect time":   {"true", `"a": {path: "/x/a.json", rotate_duration: "day"}`, "rotate_duration"},
		"two sinks a path": {"true", `"a": {path: "/x/a.json", rotate_bytes: 1}, "b": {path: "/x/a.json", rotate_bytes: 1}`, "same path"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadAuditConfig(t, tc.acls, "{enabled: true, sink: {"+tc.sinks+"}}")
			require.ErrorContains(t, err, tc.want)
		})
	}
}
