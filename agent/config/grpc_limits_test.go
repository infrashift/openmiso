// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestValidateGRPCLimits(t *testing.T) {
	t.Parallel()

	require.NoError(t, validateGRPCLimits(0, time.Second))
	require.NoError(t, validateGRPCLimits(200, 5*time.Second))
	require.EqualError(t, validateGRPCLimits(-1, time.Second), grpcMaxConnsNegativeMsg)
	require.EqualError(t, validateGRPCLimits(200, 0), grpcHandshakeTimeoutMsg)
}
