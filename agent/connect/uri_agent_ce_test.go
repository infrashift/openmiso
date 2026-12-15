// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpiffeIDAgentURI(t *testing.T) {
	t.Run("default partition", func(t *testing.T) {
		agent := &SpiffeIDAgent{
			Host:       "1234.miso",
			Datacenter: "dc1",
			Agent:      "123",
		}

		require.Equal(t, "spiffe://1234.miso/agent/client/dc/dc1/id/123", agent.URI().String())
	})

	t.Run("the URI keeps the partition (ADR-0025)", func(t *testing.T) {
		agent := &SpiffeIDAgent{
			Host:       "1234.miso",
			Partition:  "foobar",
			Datacenter: "dc1",
			Agent:      "123",
		}

		require.Equal(t, "spiffe://1234.miso/ap/foobar/agent/client/dc/dc1/id/123", agent.URI().String())
		require.Equal(t, "foobar", agent.GetEnterpriseMeta().PartitionOrDefault())
		parsed, err := ParseCertURI(agent.URI())
		require.NoError(t, err)
		require.Equal(t, agent, parsed)
	})
}
