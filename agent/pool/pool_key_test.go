// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package pool

import (
	"context"
	"io"
	"log"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/tlsutil"
)

// serveMux accepts connections, reads the multiplex byte, and keeps a yamux
// server session on each connection until the listener closes.
func serveMux(t *testing.T, ln net.Listener) {
	t.Helper()
	go func() {
		// semscope: allow(NASA-P10-02) the loop ends when the test closes the listener
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 1)
			if _, err := conn.Read(buf); err != nil {
				if cerr := conn.Close(); cerr != nil {
					return
				}
				continue
			}
			if _, err := yamux.Server(conn, nil); err != nil {
				if cerr := conn.Close(); cerr != nil {
					return
				}
			}
		}
	}()
}

// TestConnPool_SameNodeAndAddressInTwoDatacenters checks that two servers in
// two datacenters with the same node name and address get two connections.
// Before, the pool gave the connection of the first datacenter to the second.
func TestConnPool_SameNodeAndAddressInTwoDatacenters(t *testing.T) {
	t.Parallel()

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ln.Close()) })
	serveMux(t, ln)

	tlsConf, err := tlsutil.NewConfigurator(&tlsutil.Config{}, logging.NewDiscard())
	require.NoError(t, err)
	p := &ConnPool{
		Logger:          log.New(io.Discard, "", 0),
		MaxTime:         time.Minute,
		MaxStreams:      4,
		TLSConfigurator: tlsConf,
		Datacenter:      "dc1",
	}
	t.Cleanup(func() { require.NoError(t, p.Shutdown()) })
	p.once.Do(p.init)

	c1, err := p.acquire("dc1", "server-0", ln.Addr())
	require.NoError(t, err)
	c2, err := p.acquire("dc2", "server-0", ln.Addr())
	require.NoError(t, err)
	require.NotSame(t, c1, c2, "each datacenter must get its own connection")

	c3, err := p.acquire("dc1", "server-0", ln.Addr())
	require.NoError(t, err)
	require.Same(t, c1, c3, "the pool must reuse the connection of the same datacenter")
}
