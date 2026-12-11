// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/metadata"
)

// TestWanFloodAddr checks that an IPv6 address gets brackets.
func TestWanFloodAddr(t *testing.T) {
	t.Parallel()

	v4 := &metadata.Server{Addr: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 8300}, WanJoinPort: 8302}
	addr, err := wanFloodAddr(v4)
	require.NoError(t, err)
	require.Equal(t, "10.0.0.1:8302", addr)

	v6 := &metadata.Server{Addr: &net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 8300}, WanJoinPort: 8302}
	addr, err = wanFloodAddr(v6)
	require.NoError(t, err)
	require.Equal(t, "[2001:db8::1]:8302", addr)

	noPort := &metadata.Server{Addr: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 8300}}
	_, err = wanFloodAddr(noPort)
	require.Error(t, err)
}
