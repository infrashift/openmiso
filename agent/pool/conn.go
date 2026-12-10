// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pool

type RPCType byte

func (t RPCType) ALPNString() string {
	switch t {
	case RPCConsul:
		return ALPNRPCConsul
	case RPCRaft:
		return ALPNRPCRaft
	case RPCMultiplex:
		return "" // unsupported
	case RPCTLS:
		return "" // unsupported
	case RPCMultiplexV2:
		return ALPNRPCMultiplexV2
	case RPCSnapshot:
		return ALPNRPCSnapshot
	case RPCGossip:
		return ALPNRPCGossip
	case RPCTLSInsecure:
		return "" // unsupported
	case RPCGRPC:
		return ALPNRPCGRPC
	default:
		return "" // unsupported
	}
}

const (
	// keep numbers unique.
	RPCConsul      RPCType = 0
	RPCRaft        RPCType = 1
	RPCMultiplex   RPCType = 2 // Old Muxado byte, no longer supported.
	RPCTLS         RPCType = 3
	RPCMultiplexV2 RPCType = 4
	RPCSnapshot    RPCType = 5
	RPCGossip      RPCType = 6
	// RPCTLSInsecure is used to flag RPC calls that require verify
	// incoming to be disabled, even when it is turned on in the
	// configuration. At the time of writing there is only AutoEncrypt.Sign
	// that is supported and it might be the only one there
	// ever is.
	RPCTLSInsecure RPCType = 7
	RPCGRPC        RPCType = 8
	// The value 9 is not used. The v2 resource API used it to send Raft writes to the leader.

	// RPCMaxTypeValue is the maximum rpc type byte value currently used for the
	// various protocols riding over our "rpc" port.
	//
	// Currently our 0-9 values are mutually exclusive with any valid first byte
	// of a TLS header.  The first TLS header byte will begin with a TLS content
	// type and the values 0-19 are all explicitly unassigned and marked as
	// requiring coordination. RFC 7983 does the marking and goes into some
	// details about multiplexing connections and identifying TLS.
	//
	// We use this value to determine if the incoming request is actual real
	// native TLS (where we can de-multiplex based on ALPN protocol) or our older
	// type-byte system when new connections are established.
	//
	// NOTE: if you add new RPCTypes beyond this value, you must similarly bump
	// this value.
	RPCMaxTypeValue = 9
)

// The ALPN protocol names identify the RPC protocols on a native TLS
// connection. Each name agrees with the RPC type in its line comment.
const (
	// regular old rpc (note there is no equivalent of RPCMultiplex, RPCTLS, or RPCTLSInsecure)
	ALPNRPCConsul      = "consul/rpc-single"   // RPCConsul
	ALPNRPCRaft        = "consul/raft"         // RPCRaft
	ALPNRPCMultiplexV2 = "consul/rpc-multi"    // RPCMultiplexV2
	ALPNRPCSnapshot    = "consul/rpc-snapshot" // RPCSnapshot
	ALPNRPCGossip      = "consul/rpc-gossip"   // RPCGossip
	ALPNRPCGRPC        = "consul/rpc-grpc"     // RPCGRPC
	// wan federation additions
	ALPNWANGossipPacket = "consul/wan-gossip/packet"
	ALPNWANGossipStream = "consul/wan-gossip/stream"
)

// RPCNextProtos returns the ALPN protocol names that a server accepts on the
// RPC port. Each call returns a new slice, so a caller can change it.
func RPCNextProtos() []string {
	return []string{
		ALPNRPCConsul,
		ALPNRPCRaft,
		ALPNRPCMultiplexV2,
		ALPNRPCSnapshot,
		ALPNRPCGossip,
		ALPNRPCGRPC,
		ALPNWANGossipPacket,
		ALPNWANGossipStream,
	}
}
