// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/go-msgpack/v2/codec"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

func TestRestoreFromEnterprise(t *testing.T) {
	logger := logging.ToSlog(testutil.Logger(t))

	fsm := NewFromDeps(Deps{
		Logger: logger,
		NewStateStore: func() *state.Store {
			return state.NewStateStore(nil)
		},
	})

	// Verify that Consul CE shows a correct message when it cannot
	//  restore entries from a Consul Ent snapshot.
	buf := bytes.NewBuffer(nil)
	sink := &MockSink{buf, false}

	type EntMock struct {
		ID   int
		Type string
	}

	entMockEntry := EntMock{
		ID:   65,
		Type: "An OpenMiso Ent Log Type",
	}

	// Write the header
	header := SnapshotHeader{
		LastIndex: 0,
	}
	encoder := codec.NewEncoder(sink, structs.MsgpackHandle)
	require.NoError(t, encoder.Encode(&header))
	_, err := sink.Write([]byte{byte(structs.MessageType(entMockEntry.ID))}) //nolint:gosec // G115: the mock ID is 65.
	require.NoError(t, err)
	require.NoError(t, encoder.Encode(entMockEntry))

	require.EqualError(t, fsm.Restore(sink), "msg type <65> is not a known log entry. OpenMiso cannot restore it")
	require.NoError(t, sink.Cancel())
}
