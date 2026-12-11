// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpiffeIDMeshGatewayURI(t *testing.T) {
	t.Run("default partition", func(t *testing.T) {
		mgw := &SpiffeIDMeshGateway{
			Host:       "1234.miso",
			Datacenter: "dc1",
		}

		require.Equal(t, "spiffe://1234.miso/gateway/mesh/dc/dc1", mgw.URI().String())
	})

	t.Run("partitions are ignored", func(t *testing.T) {
		mgw := &SpiffeIDMeshGateway{
			Host:       "1234.miso",
			Partition:  "foobar",
			Datacenter: "dc1",
		}

		require.Equal(t, "spiffe://1234.miso/gateway/mesh/dc/dc1", mgw.URI().String())
	})
}
