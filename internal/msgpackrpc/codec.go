// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package msgpackrpc gives the net/rpc client codec and server codec that the
// RPC of OpenMiso uses. The codec writes and reads MessagePack with
// go-msgpack/v2. The decoder of go-msgpack/v2 does not allocate the full length
// that a message header gives before the data arrives (CVE-2026-87106). The
// package replaces net-rpc-msgpackrpc of consul-net-rpc.
package msgpackrpc

import (
	"bufio"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"

	"github.com/hashicorp/consul-net-rpc/net/rpc"
	"github.com/hashicorp/go-msgpack/v2/codec"
	"github.com/hashicorp/go-multierror"

	"github.com/infrashift/openmiso/lib/assert"
)

// MsgpackCodec implements rpc.ClientCodec and rpc.ServerCodec with
// MessagePack.
type MsgpackCodec struct {
	conn      net.Conn
	bufR      *bufio.Reader
	bufW      *bufio.Writer
	enc       *codec.Encoder
	dec       *codec.Decoder
	writeLock sync.Mutex
	closed    atomic.Bool
	seq       atomic.Uint64
}

// NewCodecFromHandle returns a codec for conn that uses the handle h. The
// codec can buffer the reads, the writes or both.
func NewCodecFromHandle(bufReads, bufWrites bool, conn net.Conn, h *codec.MsgpackHandle) *MsgpackCodec {
	assert.That(conn != nil, "msgpackrpc: the connection is nil")
	assert.That(h != nil, "msgpackrpc: the handle is nil")
	cc := &MsgpackCodec{conn: conn}
	if bufReads {
		cc.bufR = bufio.NewReader(conn)
		cc.dec = codec.NewDecoder(cc.bufR, h)
	} else {
		cc.dec = codec.NewDecoder(conn, h)
	}
	if bufWrites {
		cc.bufW = bufio.NewWriter(conn)
		cc.enc = codec.NewEncoder(cc.bufW, h)
	} else {
		cc.enc = codec.NewEncoder(conn, h)
	}
	return cc
}

// ReadRequestHeader reads the header of a request.
func (cc *MsgpackCodec) ReadRequestHeader(r *rpc.Request) error {
	return cc.read(r)
}

// ReadRequestBody reads the body of a request.
func (cc *MsgpackCodec) ReadRequestBody(out any) error {
	return cc.read(out)
}

// WriteResponse writes the header and the body of a response.
func (cc *MsgpackCodec) WriteResponse(r *rpc.Response, body any) error {
	cc.writeLock.Lock()
	defer cc.writeLock.Unlock()
	return cc.write(r, body)
}

// ReadResponseHeader reads the header of a response.
func (cc *MsgpackCodec) ReadResponseHeader(r *rpc.Response) error {
	return cc.read(r)
}

// ReadResponseBody reads the body of a response.
func (cc *MsgpackCodec) ReadResponseBody(out any) error {
	return cc.read(out)
}

// WriteRequest writes the header and the body of a request.
func (cc *MsgpackCodec) WriteRequest(r *rpc.Request, body any) error {
	cc.writeLock.Lock()
	defer cc.writeLock.Unlock()
	return cc.write(r, body)
}

// SourceAddr gives the address of the other end of the connection.
func (cc *MsgpackCodec) SourceAddr() net.Addr {
	return cc.conn.RemoteAddr()
}

// Close closes the connection. A second call does nothing.
func (cc *MsgpackCodec) Close() error {
	if !cc.closed.CompareAndSwap(false, true) {
		return nil
	}
	return cc.conn.Close()
}

// nextSeq gives the sequence number for the next request on this codec.
func (cc *MsgpackCodec) nextSeq() uint64 {
	return cc.seq.Add(1)
}

func (cc *MsgpackCodec) write(header, body any) error {
	if cc.closed.Load() {
		return io.EOF
	}
	if err := cc.enc.Encode(header); err != nil {
		return ioCause(err)
	}
	if err := cc.enc.Encode(body); err != nil {
		return ioCause(err)
	}
	if cc.bufW != nil {
		return cc.bufW.Flush()
	}
	return nil
}

func (cc *MsgpackCodec) read(obj any) error {
	if cc.closed.Load() {
		return io.EOF
	}
	// A nil obj reads the value and discards it.
	if obj == nil {
		var discard any
		return ioCause(cc.dec.Decode(&discard))
	}
	return ioCause(cc.dec.Decode(obj))
}

// causer is the method of a go-msgpack/v2 error that gives the cause.
type causer interface {
	Cause() error
}

// ioCause gives the error of the connection when err wraps one. go-msgpack/v2
// puts a read or write error in its own error type, which has no Unwrap
// method. The callers look for io.EOF and for a net.Error, so the codec
// returns the error of the connection itself. Other errors do not change.
func ioCause(err error) error {
	var c causer
	if !errors.As(err, &c) {
		return err
	}
	cause := c.Cause()
	var netErr net.Error
	if errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF) ||
		errors.Is(cause, net.ErrClosed) || errors.As(cause, &netErr) {
		return cause
	}
	return err
}

// seqSource gives the sequence number of the next request.
type seqSource interface {
	nextSeq() uint64
}

// CallWithCodec sends one request on cc and reads the response into resp.
// An error that the server sends comes back as an rpc.ServerError.
func CallWithCodec(cc rpc.ClientCodec, method string, args, resp any) error {
	assert.That(cc != nil, "msgpackrpc: the codec is nil")
	request := rpc.Request{Seq: 1, ServiceMethod: method}
	if s, ok := cc.(seqSource); ok {
		request.Seq = s.nextSeq()
	}
	if err := cc.WriteRequest(&request, args); err != nil {
		return err
	}
	var response rpc.Response
	if err := cc.ReadResponseHeader(&response); err != nil {
		return err
	}
	if response.Error != "" {
		err := errors.New(response.Error)
		if readErr := cc.ReadResponseBody(nil); readErr != nil {
			err = multierror.Append(err, readErr)
		}
		return rpc.ServerError(err.Error())
	}
	return cc.ReadResponseBody(resp)
}
