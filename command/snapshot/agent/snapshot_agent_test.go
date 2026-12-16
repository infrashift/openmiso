// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/cli"
	"github.com/stretchr/testify/require"

	misoagent "github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/snapshot"
	"github.com/infrashift/openmiso/testrpc"
)

func TestSnapshotAgentCommand_noTabs(t *testing.T) {
	t.Parallel()
	require.NotContains(t, New(cli.NewMockUi(), nil).Help(), "\t")
}

func startAgent(t *testing.T) (*misoagent.TestAgent, *api.Client) {
	t.Helper()
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	a := misoagent.NewTestAgent(t, "")
	t.Cleanup(func() { _ = a.Shutdown() }) //nolint:errcheck // a test can stop the agent before.
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")
	client := a.Client()
	return a, client
}

// TestSnapshotAgentCommand_OneSnapshot checks the interval 0.
func TestSnapshotAgentCommand_OneSnapshot(t *testing.T) {
	t.Parallel()
	a, client := startAgent(t)
	dir := t.TempDir()
	config := writeConfig(t, "a.cue", fmt.Sprintf(
		`snapshot_agent: {snapshot: {interval: "0", retain: 2}, backup_destinations: local_storage: [{path: %q}]}`, dir))
	args := []string{"-http-addr=" + a.HTTPAddr(), "-config", config}
	store := &localStore{dir: dir}
	for _, want := range []int{1, 2, 2} {
		ui := cli.NewMockUi()
		require.Zero(t, New(ui, nil).Run(args), ui.ErrorWriter.String())
		stored, unverified, err := store.ids()
		require.NoError(t, err)
		require.Len(t, stored, want)
		require.Empty(t, unverified)
	}
	stored, _, err := store.ids()
	require.NoError(t, err)
	info, err := os.Stat(store.path(stored[1]))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	f, err := os.Open(store.path(stored[1]))
	require.NoError(t, err)
	_, err = snapshot.Verify(f)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	services, err := client.Agent().Services()
	require.NoError(t, err)
	require.Empty(t, services)

	for _, extra := range [][]string{{"-http-addr=127.0.0.1:1"}, {"-log-level=loud"}, {"-datacenter=dc9"}, {"file.snap"}} {
		require.Equal(t, 1, New(cli.NewMockUi(), nil).Run(append(args, extra...)), extra)
	}
}

// TestSnapshotAgentCommand_Schedule checks the service and the stop of the
// command with an interval.
func TestSnapshotAgentCommand_Schedule(t *testing.T) {
	t.Parallel()
	a, client := startAgent(t)
	dir := t.TempDir()
	config := writeConfig(t, "a.cue", fmt.Sprintf(`snapshot_agent: backup_destinations: local_storage: [{path: %q}]`, dir))
	shutdown, done := make(chan struct{}), make(chan int, 1)
	go func() {
		done <- New(cli.NewMockUi(), shutdown).Run([]string{"-http-addr=" + a.HTTPAddr(), "-config", config})
	}()
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) {
		checks := checksOf(r, client, "miso-snapshot")
		require.Len(r, checks, 2)
		require.Equal(r, api.HealthPassing, checks[aliveCheckName].Status)
		require.Equal(r, api.HealthPassing, checks[savingCheckName].Status)
		require.Contains(r, checks[savingCheckName].Output, "Saved snapshot")
	})
	close(shutdown)
	select {
	case code := <-done:
		require.Zero(t, code)
	case <-time.After(30 * time.Second):
		t.Fatal("the command did not stop")
	}
	services, err := client.Agent().Services()
	require.NoError(t, err)
	require.Empty(t, services)
	pair, _, err := client.KV().Get("miso-snapshot/lock", nil)
	require.NoError(t, err)
	require.NotNil(t, pair)
	require.Empty(t, pair.Session)
}

func checksOf(t require.TestingT, client *api.Client, service string) map[string]*api.AgentCheck {
	checks, err := client.Agent().ChecksWithFilter(fmt.Sprintf("ServiceName == %q", service))
	require.NoError(t, err)
	out := make(map[string]*api.AgentCheck)
	for _, check := range checks {
		out[check.Name] = check
	}
	return out
}

// startRunner starts a snapshot agent with a short interval.
func startRunner(t *testing.T, client *api.Client, name, dir string, retain int) (stop func()) {
	t.Helper()
	cfg := snapshotSettings{
		Interval: 300 * time.Millisecond, Retain: retain, Service: name, LockKey: "backup/lock", MaxFailures: 2,
	}
	logger := testutil.Logger(t).With("agent", name)
	service, err := newCatalogService(client, logger, cfg)
	require.NoError(t, err)
	r := &runner{client: client, logger: logger, store: &localStore{dir: dir}, service: service, cfg: cfg}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.run(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

// TestRunner_Failover checks that one agent takes the snapshots, and that the
// other agent continues after a stop or after failures.
func TestRunner_Failover(t *testing.T) {
	t.Parallel()
	_, client := startAgent(t)
	dirs := map[string]string{"one": t.TempDir(), "two": t.TempDir()}
	saves := func(r require.TestingT, name string) bool {
		check, ok := checksOf(r, client, name)[savingCheckName]
		return ok && check.Status == api.HealthPassing && strings.Contains(check.Output, "Saved snapshot")
	}
	stopOne := startRunner(t, client, "one", dirs["one"], 3)
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.True(r, saves(r, "one")) })
	stopTwo := startRunner(t, client, "two", dirs["two"], 3)
	retry.Run(t, func(r *retry.R) { require.Len(r, checksOf(r, client, "two"), 1) })
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) {
		stored, _, err := (&localStore{dir: dirs["one"]}).ids()
		require.NoError(r, err)
		require.Len(r, stored, 3)
	})
	stored, _, err := (&localStore{dir: dirs["two"]}).ids()
	require.NoError(t, err)
	require.Empty(t, stored)

	// The directory goes away, so agent one fails and releases the lock.
	require.NoError(t, os.RemoveAll(dirs["one"]))
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.True(r, saves(r, "two")) })
	retry.Run(t, func(r *retry.R) {
		require.NotContains(r, checksOf(r, client, "one"), savingCheckName)
	})

	// The directory is back, and agent two stops.
	require.NoError(t, os.Mkdir(dirs["one"], 0o700))
	stopTwo()
	retry.RunWith(retry.ThirtySeconds(), t, func(r *retry.R) { require.True(r, saves(r, "one")) })
	require.Empty(t, checksOf(t, client, "two"))
	stopOne()
}

func TestRunner_FirstWait(t *testing.T) {
	t.Parallel()
	r := &runner{store: &localStore{dir: t.TempDir()}, cfg: snapshotSettings{Interval: time.Hour}}
	require.Zero(t, r.firstWait())
	for _, tc := range []struct{ age, least, most time.Duration }{
		{2 * time.Hour, 0, 0},
		{time.Hour - time.Minute, 50 * time.Second, time.Minute},
		{-48 * time.Hour, time.Hour, time.Hour},
	} {
		touch(t, r.store.path(time.Now().Add(-tc.age).UnixNano()))
		require.GreaterOrEqual(t, r.firstWait(), tc.least)
		require.LessOrEqual(t, r.firstWait(), tc.most)
	}
}
