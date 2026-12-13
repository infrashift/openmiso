// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"encoding/binary"
	"io"

	"github.com/hashicorp/go-raftchunking"
	"github.com/hashicorp/raft"
	"github.com/hashicorp/raft-wal/verifier"

	"github.com/infrashift/openmiso/agent/structs"
)

// logVerificationChunkingShim puts the chunk FSM in a shim that knows the
// checkpoints of the LogStore verify.
type logVerificationChunkingShim struct {
	chunker *raftchunking.ChunkingFSM
}

// Apply implements raft.FSM.
func (s *logVerificationChunkingShim) Apply(l *raft.Log) interface{} {
	// This is a workaround. `raftchunking` does not work well when the code
	// uses the Extensions field at a lower level, as LogStore verify does. We
	// can change `raftchunking` later. For now, this works without changes to
	// the library.

	// The code must tell a checkpoint message apart from each valid chunked log
	// entry. The type byte or a data length of one byte is not enough. The
	// chunk code can split a larger log so that its last chunk is a single byte.
	// Then there is a 1 in 256 chance that it is the same as our type byte. So
	// verifier.LogStore uses a special magic value that is never the first 8
	// bytes of a valid proto encoding. The docs on that value tell why. The data
	// length of a checkpoint is 2, because msgpack encodes the nil slice as a
	// typed nil byte (0xc0).
	if len(l.Data) == 2 &&
		structs.MessageType(l.Data[0]) == (structs.RaftLogVerifierCheckpoint|structs.IgnoreUnknownTypeFlag) &&
		len(l.Extensions) > 8 &&
		binary.LittleEndian.Uint64(l.Extensions[0:8]) == verifier.ExtensionMagicPrefix {
		// Process the checkpoint here, because the lower level FSM does not know
		// about it. The LogStore did the work. We only return the index, so that
		// the caller knows the index of the checkpoint.
		return l.Index
	}
	return s.chunker.Apply(l)
}

// Snapshot implements raft.FSM
func (s *logVerificationChunkingShim) Snapshot() (raft.FSMSnapshot, error) {
	return s.chunker.Snapshot()
}

// Restore implements raft.FSM
func (s *logVerificationChunkingShim) Restore(snapshot io.ReadCloser) error {
	return s.chunker.Restore(snapshot)
}
