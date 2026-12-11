// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package msgpackrpc

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/hashicorp/go-msgpack/v2/codec"
	"github.com/stretchr/testify/require"
)

// maxTestAlloc is the most memory that one bad length can make the decoder
// allocate in these tests.
const maxTestAlloc = 16 << 20

// testConn is a net.Conn for the tests. With r set, the connection reads from
// r. Without r, it uses the embedded connection.
type testConn struct {
	net.Conn
	r *bytes.Reader
}

func (c testConn) Read(p []byte) (int, error) {
	if c.r != nil {
		return c.r.Read(p)
	}
	return c.Conn.Read(p)
}

func (testConn) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:1"))
}

// readValue gives the bytes in msg to a server codec and reads one value into
// out. A *rpc.Request out reads a request header. Any other out reads a
// request body. The function gives the number of bytes that the read
// allocated, and the error.
func readValue(t *testing.T, msg []byte, out any) (uint64, error) {
	t.Helper()
	cc := NewCodecFromHandle(true, true, testConn{r: bytes.NewReader(msg)}, &codec.MsgpackHandle{})
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var err error
	if req, ok := out.(*rpc.Request); ok {
		err = cc.ReadRequestHeader(req)
	} else {
		err = cc.ReadRequestBody(out)
	}
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, err
}

// TestCodec_LengthLimit is the regression test of CVE-2026-87106. A request
// header or body can give a length of 4 GiB. The server must not allocate
// that length before the data arrives.
func TestCodec_LengthLimit(t *testing.T) {
	// The length 0xffffffff is 4 Gi - 1.
	method := append([]byte{0x81, 0xad}, "ServiceMethod"...)
	cases := map[string]struct {
		msg []byte
		out any
	}{
		"header str32": {
			msg: append(method, 0xdb, 0xff, 0xff, 0xff, 0xff, 'a'),
			out: &rpc.Request{},
		},
		"body str32": {
			msg: []byte{0xdb, 0xff, 0xff, 0xff, 0xff, 'a'},
			out: new(string),
		},
		"body array32 of strings": {
			msg: []byte{0xdd, 0xff, 0xff, 0xff, 0xff, 0xa1, 'a'},
			out: new([]string),
		},
		"body array32 of interfaces": {
			msg: []byte{0xdd, 0xff, 0xff, 0xff, 0xff, 0x01},
			out: new([]any),
		},
		"body map32": {
			msg: []byte{0xdf, 0xff, 0xff, 0xff, 0xff, 0xa1, 'a', 0xa1, 'b'},
			out: new(map[string]string),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			alloc, err := readValue(t, tc.msg, tc.out)
			require.Error(t, err)
			require.Less(t, alloc, uint64(maxTestAlloc), "the decoder allocated %d bytes", alloc)
		})
	}
}

// TestCallWithCodec checks one call from a client codec to a server codec, and
// an error from the server.
func TestCallWithCodec(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() {
		// The Close method of a net.Pipe end always gives nil.
		require.NoError(t, client.Close())
		require.NoError(t, server.Close())
	})

	h := &codec.MsgpackHandle{}
	srv := NewCodecFromHandle(true, true, testConn{Conn: server}, h)
	go func() {
		for range 2 {
			var req rpc.Request
			if srv.ReadRequestHeader(&req) != nil {
				return
			}
			var arg string
			if srv.ReadRequestBody(&arg) != nil {
				return
			}
			resp := rpc.Response{Seq: req.Seq, ServiceMethod: req.ServiceMethod}
			if arg == "fail" {
				resp.Error = "bad argument"
			}
			if srv.WriteResponse(&resp, "echo:"+arg) != nil {
				return
			}
		}
	}()

	cli := NewCodecFromHandle(true, true, testConn{Conn: client}, h)
	require.NoError(t, client.SetDeadline(time.Now().Add(10*time.Second)))

	var out string
	require.NoError(t, CallWithCodec(cli, "Test.Echo", "hello", &out))
	require.Equal(t, "echo:hello", out)

	err := CallWithCodec(cli, "Test.Echo", "fail", &out)
	require.EqualError(t, err, "bad argument")
	require.IsType(t, rpc.ServerError(""), err)

	require.NoError(t, cli.Close())
	require.NoError(t, cli.Close())
}

// TestCodec_ConnErrors checks that a read error of the connection comes back
// without the error type of go-msgpack/v2. The connection pool looks for
// io.EOF and for a timeout.
func TestCodec_ConnErrors(t *testing.T) {
	h := &codec.MsgpackHandle{}
	eof := NewCodecFromHandle(true, true, testConn{r: bytes.NewReader(nil)}, h)
	var resp rpc.Response
	require.ErrorIs(t, eof.ReadResponseHeader(&resp), io.EOF)

	client, server := net.Pipe()
	t.Cleanup(func() {
		// The Close method of a net.Pipe end always gives nil.
		require.NoError(t, client.Close())
		require.NoError(t, server.Close())
	})
	require.NoError(t, client.SetReadDeadline(time.Now().Add(-time.Second)))
	cli := NewCodecFromHandle(true, true, testConn{Conn: client}, h)
	err := cli.ReadResponseHeader(&resp)
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
	require.NotContains(t, err.Error(), "msgpack")
}
