// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"errors"
	"time"
)

const (
	grpcMaxConnsNegativeMsg = "limits.grpc_max_conns_per_client must not be negative"
	grpcHandshakeTimeoutMsg = "limits.grpc_handshake_timeout must be more than zero"
)

// validateGRPCLimits checks the limits of the external gRPC server. A zero
// handshake timeout makes the gRPC server close each new connection at once,
// so it is an error.
func validateGRPCLimits(maxConnsPerClient int, handshakeTimeout time.Duration) error {
	if maxConnsPerClient < 0 {
		return errors.New(grpcMaxConnsNegativeMsg)
	}
	if handshakeTimeout <= 0 {
		return errors.New(grpcHandshakeTimeoutMsg)
	}
	return nil
}
