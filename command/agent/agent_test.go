// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	mcli "github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/command/cli"
	"github.com/infrashift/openmiso/logging"

	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestConfigFail tests the command line flags that cause an immediate error.
func TestConfigFail(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	dataDir := testutil.TempDir(t, "consul")
	cfg := func(text string) string {
		return "-config=" + writeCUEFile(t, text)
	}
	adv := func(key, addr string) string {
		return cfg(fmt.Sprintf("server: true\ndata_dir: %q\nbind_addr: \"10.0.0.1\"\n%s: %q", dataDir, key, addr))
	}

	tests := []struct {
		args []string
		out  string
	}{
		{
			args: []string{"agent", cfg("server: true\nbind_addr: \"10.0.0.1\"\ndatacenter: \"\"")},
			out:  "==> datacenter cannot be empty\n",
		},
		{
			args: []string{"agent", cfg("server: true\nbind_addr: \"10.0.0.1\"\ndatacenter: \"foo\""), "some-other-arg"},
			out:  "==> Unexpected extra arguments: [some-other-arg]\n",
		},
		{
			args: []string{"agent", cfg("server: true\nbind_addr: \"10.0.0.1\"")},
			out:  "==> data_dir cannot be empty\n",
		},
		{
			args: []string{"agent", adv("advertise_addr", "0.0.0.0")},
			out:  "==> Advertise address cannot be 0.0.0.0, :: or [::]\n",
		},
		{
			args: []string{"agent", adv("advertise_addr", "::")},
			out:  "==> Advertise address cannot be 0.0.0.0, :: or [::]\n",
		},
		{
			args: []string{"agent", adv("advertise_addr", "[::]")},
			out:  "==> Advertise address cannot be 0.0.0.0, :: or [::]\n",
		},
		{
			args: []string{"agent", adv("advertise_addr_wan", "0.0.0.0")},
			out:  "==> Advertise WAN address cannot be 0.0.0.0, :: or [::]\n",
		},
		{
			args: []string{"agent", adv("advertise_addr_wan", "::")},
			out:  "==> Advertise WAN address cannot be 0.0.0.0, :: or [::]\n",
		},
		{
			args: []string{"agent", adv("advertise_addr_wan", "[::]")},
			out:  "==> Advertise WAN address cannot be 0.0.0.0, :: or [::]\n",
		},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "miso", tt.args...) //nolint:gosec // G204: the test cases give the arguments.
			b, err := cmd.CombinedOutput()
			if got, want := err, "exit status 1"; got == nil || got.Error() != want {
				t.Fatalf("got err %q want %q", got, want)
			}
			if got, want := string(b), tt.out; got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

func TestRetryJoin(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	a := agent.NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	b := agent.NewTestAgent(t, `
		retry_join:     ["`+a.Config.SerfBindAddrLAN.String()+`"]
		retry_join_wan: ["`+a.Config.SerfBindAddrWAN.String()+`"]
		retry_interval: "100ms"
	`)
	t.Cleanup(func() { require.NoError(t, b.Shutdown()) })

	testrpc.WaitForLeader(t, a.RPC, "dc1")

	retry.Run(t, func(r *retry.R) {
		if got, want := len(a.LANMembersInAgentPartition()), 2; got != want {
			r.Fatalf("got %d LAN members want %d", got, want)
		}
	})

	retry.Run(t, func(r *retry.R) {
		if got, want := len(a.WANMembers()), 2; got != want {
			r.Fatalf("got %d WAN members want %d", got, want)
		}
	})
}

func TestRetryJoinFail(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	tmpDir := testutil.TempDir(t, "consul")

	ui := newCaptureUI()
	cmd := New(ui)

	args := []string{"-config=" + writeCUEFile(t, fmt.Sprintf(`
		bind_addr:      "127.0.0.1"
		data_dir:       %q
		retry_join:     ["127.0.0.1:99"]
		retry_max:      1
		retry_interval: "10ms"
	`, tmpDir))}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("bad: %d", code)
	}
}

func TestRetryJoinWanFail(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	tmpDir := testutil.TempDir(t, "consul")

	ui := newCaptureUI()
	cmd := New(ui)

	args := []string{"-config=" + writeCUEFile(t, fmt.Sprintf(`
		server:             true
		bind_addr:          "127.0.0.1"
		data_dir:           %q
		retry_join_wan:     ["127.0.0.1:99"]
		retry_max_wan:      1
		retry_interval_wan: "10ms"
	`, tmpDir))}

	if code := cmd.Run(args); code == 0 {
		t.Fatalf("bad: %d", code)
	}
}

func TestProtectDataDir(t *testing.T) {
	t.Parallel()
	dir := testutil.TempDir(t, "consul")

	if err := os.MkdirAll(filepath.Join(dir, "mdb"), 0o700); err != nil {
		t.Fatalf("err: %v", err)
	}

	cfgDir := testutil.TempDir(t, "consul-config")

	cfgFilePath := filepath.Join(cfgDir, "consul.json")
	content := fmt.Sprintf(`{"server": true, "bind_addr" : "10.0.0.1", "data_dir": %q}`, dir)
	if err := os.WriteFile(cfgFilePath, []byte(content), 0o600); err != nil {
		t.Fatalf("Unable to write file %v, got error:%v", cfgFilePath, err)
	}

	ui := newCaptureUI()
	cmd := New(ui)
	args := []string{"-config=" + cfgFilePath}
	if code := cmd.Run(args); code == 0 {
		t.Fatalf("should fail")
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, dir) {
		t.Fatalf("expected mdb dir error, got: %s", out)
	}
}

func TestBadDataDirPermissions(t *testing.T) {
	t.Parallel()
	dir := testutil.TempDir(t, "consul")
	dataDir := filepath.Join(dir, "mdb")
	if err := os.MkdirAll(dataDir, 0o400); err != nil {
		t.Fatalf("err: %v", err)
	}

	ui := newCaptureUI()
	cmd := New(ui)
	args := []string{"-config=" + writeCUEFile(t, fmt.Sprintf(`
		data_dir:  %q
		server:    true
		bind_addr: "10.0.0.1"
	`, dataDir))}
	if code := cmd.Run(args); code == 0 {
		t.Fatalf("Should fail with bad data directory permissions")
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, "Permission denied") {
		t.Fatalf("expected permission denied error, got: %s", out)
	}
}

type captureUI struct {
	*mcli.MockUi
}

func (c *captureUI) Stdout() io.Writer {
	return c.OutputWriter
}

func (c *captureUI) Stderr() io.Writer {
	return c.ErrorWriter
}

func (c *captureUI) HeaderOutput(_ string) {
}

func (c *captureUI) ErrorOutput(_ string) {
}

func (c *captureUI) WarnOutput(_ string) {
}

func (c *captureUI) SuccessOutput(_ string) {
}

func (c *captureUI) UnchangedOutput(_ string) {
}

func (c *captureUI) Table(_ *cli.Table) {
}

// writeCUEFile writes the CUE text to a new file and returns its path.
func writeCUEFile(t *testing.T, text string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.cue")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func newCaptureUI() *captureUI {
	return &captureUI{MockUi: mcli.NewMockUi()}
}

func TestValidateOnly(t *testing.T) {
	t.Parallel()
	dir := testutil.TempDir(t, "miso-config")
	writeCUE := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := writeCUE("a.cue", `datacenter: string @tag(dc)
data_dir:  "/tmp/miso"
bind_addr: "127.0.0.1"`)
	b := writeCUE("b.cue", `services: web: port: 80`)
	c := writeCUE("c.cue", `datacenter: "west"`)

	ui := newCaptureUI()
	code := New(ui).Run([]string{"-validate-only", "-config=" + a, "-config=" + b, "-tag", "dc=east"})
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, ui.ErrorWriter.String())
	}
	want := `datacenter: "east" @tag(dc)
data_dir:   "/tmp/miso"
bind_addr:  "127.0.0.1"
services: web: port: 80
`
	if got := ui.OutputWriter.String(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	ui = newCaptureUI()
	code = New(ui).Run([]string{"-validate-only", "-config=" + a, "-config=" + c, "-tag", "dc=east"})
	if code == 0 || !strings.Contains(ui.ErrorWriter.String(), "conflicting values") {
		t.Fatalf("want a conflict, got code %d: %s", code, ui.ErrorWriter.String())
	}

	ui = newCaptureUI()
	code = New(ui).Run([]string{"-validate-only", "-config=" + b, "-tag", "dc=east"})
	if code == 0 || !strings.Contains(ui.ErrorWriter.String(), `the tag "dc" is not declared`) {
		t.Fatalf("want an undeclared tag error, got code %d: %s", code, ui.ErrorWriter.String())
	}
}

func TestVersionFlag(t *testing.T) {
	t.Parallel()
	ui := newCaptureUI()
	c := New(ui)
	if code := c.Run([]string{"-version"}); code != 0 {
		t.Fatalf("exit code %d: %s", code, ui.ErrorWriter.String())
	}
	if got := ui.OutputWriter.String(); got != c.versionHuman+"\n" {
		t.Fatalf("got %q, want %q", got, c.versionHuman)
	}
}

// TestWaitLeave verifies the exit code and the log line of each end of the
// graceful leave. The old code logged the first signal, not the second signal.
func TestWaitLeave(t *testing.T) {
	t.Parallel()

	newCmd := func() (*cmd, *strings.Builder) {
		var buf strings.Builder
		logger := slog.New(logging.NewHandler(&buf, nil))
		return &cmd{logger: logger}, &buf
	}

	t.Run("second signal", func(t *testing.T) {
		c, buf := newCmd()
		signalCh := make(chan os.Signal, 1)
		signalCh <- syscall.SIGTERM
		require.Equal(t, 1, c.waitLeave(signalCh, make(chan struct{}), time.Hour))
		require.Contains(t, buf.String(), "Caught second signal, Exiting: signal=terminated")
	})

	t.Run("timeout", func(t *testing.T) {
		c, buf := newCmd()
		require.Equal(t, 1, c.waitLeave(make(chan os.Signal), make(chan struct{}), time.Millisecond))
		require.Contains(t, buf.String(), "Timeout on graceful leave. Exiting")
	})

	t.Run("graceful", func(t *testing.T) {
		c, buf := newCmd()
		gracefulCh := make(chan struct{})
		close(gracefulCh)
		require.Equal(t, 0, c.waitLeave(make(chan os.Signal), gracefulCh, time.Hour))
		require.Contains(t, buf.String(), "Graceful exit completed")
	})
}
