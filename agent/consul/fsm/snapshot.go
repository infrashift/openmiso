// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"errors"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"
	"github.com/hashicorp/go-raftchunking"
	"github.com/hashicorp/raft"

	"github.com/hashicorp/go-msgpack/v2/codec"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
)

// SnapshotSummaries returns the summary metrics of the FSM snapshot.
func SnapshotSummaries() []prometheus.SummaryDefinition {
	return []prometheus.SummaryDefinition{
		{
			Name: []string{metricFSM, "persist"},
			Help: "Measures the time it takes to persist the FSM to a raft snapshot.",
		},
	}
}

// snapshot gives a snapshot of the current state. Readers can use it
// at the same time as operations that change the live state.
type snapshot struct {
	state      *state.Snapshot
	chunkState *raftchunking.State
}

// SnapshotHeader is the first entry in our snapshot
type SnapshotHeader struct {
	// LastIndex is the last index that affects the data.
	// The restore uses it for watchers.
	LastIndex uint64
}

// restorer loads one record type of a snapshot back into the state store.
//
// semscope: allow(NASA-P10-09) the restorer table holds one function for each record type.
type restorer func(header *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error

// Persist saves the FSM snapshot out to the given sink.
func (s *snapshot) Persist(sink raft.SnapshotSink) error {
	defer metrics.MeasureSince([]string{metricFSM, "persist"}, time.Now())

	// Write the header
	header := SnapshotHeader{
		LastIndex: s.state.LastIndex(),
	}
	encoder := codec.NewEncoder(sink, structs.MsgpackHandle)
	if err := encoder.Encode(&header); err != nil {
		return errors.Join(err, sink.Cancel())
	}

	// Write the FSM state.
	//
	// TODO(ADR-0013): Phase 7 writes the tenancy records here, before the CE
	// records. The restore of the CE records needs the tenancy objects.
	if err := persistCE(s, sink, encoder); err != nil {
		return errors.Join(err, sink.Cancel())
	}

	// Persist the state of the chunk FSM.
	if s.chunkState == nil {
		return nil
	}
	if _, err := sink.Write([]byte{byte(structs.ChunkingStateType)}); err != nil {
		return err
	}
	if err := encoder.Encode(s.chunkState); err != nil {
		return err
	}

	return nil
}

func (s *snapshot) Release() {
	s.state.Close()
}
