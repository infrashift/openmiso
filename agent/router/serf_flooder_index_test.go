// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package router

import (
	"net"
	"testing"

	"github.com/hashicorp/serf/serf"
	"github.com/stretchr/testify/require"
)

func floodTestMember(name, dc string, status serf.MemberStatus) serf.Member {
	return serf.Member{
		Name:   name,
		Addr:   net.ParseIP("10.0.0.1"),
		Port:   8302,
		Status: status,
		Tags: map[string]string{
			"role":  "consul",
			"dc":    dc,
			"port":  "8300",
			"build": "1.16.3:1123b47",
			"vsn":   "2",
		},
	}
}

// TestFloodIndex checks that only alive servers of the local datacenter are in
// the index. The flood must join a server that left or failed again.
func TestFloodIndex(t *testing.T) {
	t.Parallel()

	client := floodTestMember("c1.dc1", "dc1", serf.StatusAlive)
	client.Tags["role"] = "node"
	members := []serf.Member{
		floodTestMember("alive.dc1", "dc1", serf.StatusAlive),
		floodTestMember("failed.dc1", "dc1", serf.StatusFailed),
		floodTestMember("left.dc1", "dc1", serf.StatusLeft),
		floodTestMember("leaving.dc1", "dc1", serf.StatusLeaving),
		floodTestMember("remote.dc2", "dc2", serf.StatusAlive),
		client,
	}

	index := floodIndex("dc1", members)
	require.Len(t, index, 1)
	require.Contains(t, index, "alive")
}
