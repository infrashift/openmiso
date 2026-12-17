// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"bytes"
	"testing"
	"time"

	"github.com/hashicorp/go-msgpack/v2/codec"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// legacyAutopilotConfig is the autopilot configuration before ADR-0033. It
// has the three removed settings.
type legacyAutopilotConfig struct {
	CleanupDeadServers      bool
	LastContactThreshold    time.Duration
	MaxTrailingLogs         uint64
	MinQuorum               uint
	ServerStabilizationTime time.Duration
	RedundancyZoneTag       string
	DisableUpgradeMigration bool
	UpgradeVersionTag       string
}

// legacyAutopilotRequest is a raft entry of the autopilot configuration
// before ADR-0033.
type legacyAutopilotRequest struct {
	Datacenter string
	Config     legacyAutopilotConfig
}

func legacyConfig() legacyAutopilotConfig {
	return legacyAutopilotConfig{
		CleanupDeadServers:      true,
		LastContactThreshold:    7 * time.Second,
		MaxTrailingLogs:         123,
		MinQuorum:               3,
		ServerStabilizationTime: 11 * time.Second,
		RedundancyZoneTag:       "zone",
		DisableUpgradeMigration: true,
		UpgradeVersionTag:       "build",
	}
}

// requireLegacyValues checks that the store has the kept values of
// legacyConfig.
func requireLegacyValues(t *testing.T, fsm *FSM) {
	t.Helper()
	_, config, err := fsm.state.AutopilotConfig()
	require.NoError(t, err)
	require.NotNil(t, config)
	require.True(t, config.CleanupDeadServers)
	require.Equal(t, 7*time.Second, config.LastContactThreshold)
	require.Equal(t, uint64(123), config.MaxTrailingLogs)
	require.Equal(t, uint(3), config.MinQuorum)
	require.Equal(t, 11*time.Second, config.ServerStabilizationTime)
}

// TestFSM_AutopilotEntryWithRemovedFields applies a raft entry that has the
// removed autopilot settings. The FSM ignores them and keeps the others.
func TestFSM_AutopilotEntryWithRemovedFields(t *testing.T) {
	t.Parallel()
	fsm, err := New(nil, testutil.Logger(t))
	require.NoError(t, err)

	req := legacyAutopilotRequest{Datacenter: "dc1", Config: legacyConfig()}
	buf, err := structs.Encode(structs.AutopilotRequestType, req)
	require.NoError(t, err)
	resp := fsm.Apply(makeLog(buf))
	if respErr, ok := resp.(error); ok {
		require.NoError(t, respErr)
	}
	requireLegacyValues(t, fsm)
}

// TestFSM_AutopilotSnapshotWithRemovedFields restores a snapshot record that
// has the removed autopilot settings.
func TestFSM_AutopilotSnapshotWithRemovedFields(t *testing.T) {
	t.Parallel()
	fsm, err := New(nil, testutil.Logger(t))
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, codec.NewEncoder(&buf, structs.MsgpackHandle).Encode(legacyConfig()))

	restore := fsm.state.Restore()
	require.NoError(t, restoreAutopilot(nil, restore, codec.NewDecoder(&buf, structs.MsgpackHandle)))
	require.NoError(t, restore.Commit())
	requireLegacyValues(t, fsm)
}
