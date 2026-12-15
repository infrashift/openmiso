// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package labelmux

import (
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/hashicorp/memberlist"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

// testTransport returns a NetTransport on a free port of 127.0.0.1.
func testTransport(t *testing.T) *memberlist.NetTransport {
	t.Helper()
	nt, err := memberlist.NewNetTransport(&memberlist.NetTransportConfig{
		BindAddrs: []string{"127.0.0.1"},
		BindPort:  0,
		Logger:    log.New(io.Discard, "", 0),
	})
	require.NoError(t, err)
	return nt
}

// testMux returns a Mux on a new transport and its address. The Mux shuts
// down at the end of the test.
func testMux(t *testing.T) (m *Mux, addr string) {
	t.Helper()
	nt := testTransport(t)
	m = New(nt, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { require.NoError(t, m.Shutdown()) })
	return m, fmt.Sprintf("127.0.0.1:%d", nt.GetAutoBindPort())
}

// testDial opens a TCP stream to addr. The stream closes at the end of
// the test.
func testDial(t *testing.T, addr string) net.Conn {
	t.Helper()
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(t.Context(), "tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := conn.Close(); closeErr != nil {
			t.Logf("the stream is closed: %v", closeErr)
		}
	})
	return conn
}

func TestMux_Route(t *testing.T) {
	t.Parallel()
	m, _ := testMux(t)
	r, err := m.Route("a")
	require.NoError(t, err)
	require.Equal(t, "a", r.Label())
	_, err = m.Route("a")
	require.ErrorIs(t, err, ErrRouteExists)
	_, err = m.Route(string(make([]byte, memberlist.LabelMaxSize+1)))
	require.ErrorContains(t, err, "too long")

	require.NoError(t, r.Shutdown())
	_, err = m.Route("a")
	require.NoError(t, err, "a closed route frees its label")
	require.ElementsMatch(t, []string{"a"}, m.Labels())

	require.NoError(t, m.Shutdown())
	_, err = m.Route("b")
	require.ErrorIs(t, err, ErrMuxShutdown)
	require.NoError(t, m.Shutdown(), "a second shutdown does nothing")
}

func TestMux_Packets(t *testing.T) {
	t.Parallel()
	m, addr := testMux(t)
	plain, err := m.Route("")
	require.NoError(t, err)
	labeled, err := m.Route("partition:a")
	require.NoError(t, err)

	sender := testTransport(t)
	t.Cleanup(func() { require.NoError(t, sender.Shutdown()) })

	send := func(label, body string) {
		buf, addErr := memberlist.AddLabelHeaderToPacket([]byte(body), label)
		require.NoError(t, addErr)
		_, writeErr := sender.WriteTo(buf, addr)
		require.NoError(t, writeErr)
	}
	receive := func(ch <-chan *memberlist.Packet) string {
		select {
		case p := <-ch:
			return string(p.Buf)
		case <-time.After(5 * time.Second):
			t.Fatal("no packet")
			return ""
		}
	}

	send("partition:a", "to-a")
	require.Equal(t, "to-a", receive(labeled.PacketCh()), "the Mux removes the label")
	send("", "to-plain")
	require.Equal(t, "to-plain", receive(plain.PacketCh()))

	send("partition:b", "lost")
	send("", "after")
	require.Equal(t, "after", receive(plain.PacketCh()), "the Mux drops a packet with an unknown label")
	select {
	case p := <-labeled.PacketCh():
		t.Fatalf("unexpected packet %q", p.Buf)
	default:
	}
}

func TestMux_Streams(t *testing.T) {
	t.Parallel()
	m, addr := testMux(t)
	labeled, err := m.Route("partition:a")
	require.NoError(t, err)

	dial := func(label, body string) net.Conn {
		conn := testDial(t, addr)
		require.NoError(t, memberlist.AddLabelHeaderToStream(conn, label))
		_, writeErr := conn.Write([]byte(body))
		require.NoError(t, writeErr)
		return conn
	}

	dial("partition:a", "hello")
	select {
	case conn := <-labeled.StreamCh():
		buf := make([]byte, 5)
		_, readErr := io.ReadFull(conn, buf)
		require.NoError(t, readErr)
		require.Equal(t, "hello", string(buf), "the Mux removes the label of the stream")
		require.NoError(t, conn.Close())
	case <-time.After(5 * time.Second):
		t.Fatal("no stream")
	}

	unknown := dial("partition:b", "x")
	require.NoError(t, unknown.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, readErr := unknown.Read(make([]byte, 1))
	closed := errors.Is(readErr, io.EOF) || errors.Is(readErr, syscall.ECONNRESET)
	require.True(t, closed, "the Mux closes a stream with an unknown label: %v", readErr)
}

// testPool returns a memberlist pool with label on route r. The pool shuts
// down at the end of the test.
func testPool(t *testing.T, m *Mux, name, label string) *memberlist.Memberlist {
	t.Helper()
	r, err := m.Route(label)
	require.NoError(t, err)
	conf := memberlist.DefaultLANConfig()
	conf.Name = name
	conf.Transport = r
	conf.Label = label
	conf.SkipInboundLabelCheck = true
	conf.BindAddr = "127.0.0.1"
	_, port, err := r.FinalAdvertiseAddr("", 0)
	require.NoError(t, err)
	conf.BindPort, conf.AdvertisePort = port, port
	conf.Logger = log.New(io.Discard, "", 0)
	ml, err := memberlist.Create(conf)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ml.Shutdown()) })
	return ml
}

// TestMux_Pools checks that the pools of two labels share one port of each
// node and do not see the members of each other.
func TestMux_Pools(t *testing.T) {
	t.Parallel()
	m1, addr1 := testMux(t)
	m2, _ := testMux(t)

	plain1 := testPool(t, m1, "node1", "")
	labeled1 := testPool(t, m1, "node1", "partition:a")
	plain2 := testPool(t, m2, "node2", "")
	labeled2 := testPool(t, m2, "node2", "partition:a")
	other2 := testPool(t, m2, "node3", "partition:b")

	_, err := plain2.Join([]string{addr1})
	require.NoError(t, err)
	_, err = labeled2.Join([]string{addr1})
	require.NoError(t, err)
	_, err = other2.Join([]string{addr1})
	require.Error(t, err, "node1 has no pool for partition:b")

	retry.Run(t, func(r *retry.R) {
		require.Equal(r, 2, plain1.NumMembers())
		require.Equal(r, 2, labeled1.NumMembers())
	})
	require.Equal(t, 1, other2.NumMembers())
}

// TestMux_ShutdownWithWaitingStreams checks that Shutdown does not wait for
// the streams that the routes did not take, or for a stream without a
// label.
func TestMux_ShutdownWithWaitingStreams(t *testing.T) {
	t.Parallel()
	nt := testTransport(t)
	addr := fmt.Sprintf("127.0.0.1:%d", nt.GetAutoBindPort())
	m := New(nt, slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := m.Route("partition:a")
	require.NoError(t, err)

	for i := 0; i < 4; i++ {
		conn := testDial(t, addr)
		if i%2 == 0 {
			require.NoError(t, memberlist.AddLabelHeaderToStream(conn, "partition:a"))
		}
	}
	time.Sleep(100 * time.Millisecond)

	done := make(chan error, 1)
	go func() { done <- m.Shutdown() }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown waits for the streams")
	}
}
