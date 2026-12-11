// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package external contains the gRPC server of the external gRPC ports and
// the services that it serves.
package external

import (
	"net"

	"github.com/hashicorp/go-connlimit"

	"github.com/infrashift/openmiso/lib/assert"
)

// rejectLogger is the part of the agent logger that LimitListener uses.
type rejectLogger interface {
	Warn(msg string, args ...interface{})
}

// limitListener closes each new TCP connection that is more than the limit of
// one client IP address (CVE-2026-15972). A Unix socket connection has no
// client IP address, so the limit does not apply to it. The file permissions
// of the socket control access to it.
type limitListener struct {
	net.Listener
	limiter *connlimit.Limiter
	logger  rejectLogger
}

// LimitListener returns a listener that applies the limiter to each TCP
// connection.
func LimitListener(l net.Listener, limiter *connlimit.Limiter, logger rejectLogger) net.Listener {
	assert.That(l != nil, "the listener must not be nil")
	assert.That(limiter != nil, "the limiter must not be nil")
	assert.That(logger != nil, "the logger must not be nil")
	return &limitListener{Listener: l, limiter: limiter, logger: logger}
}

// Accept returns the next connection that is in the limit. It closes each
// connection that is more than the limit and then waits for the next one.
func (l *limitListener) Accept() (net.Conn, error) {
	// semscope: allow(NASA-P10-02) the accept loop runs until the listener returns a connection in the limit or an error
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if _, isTCP := conn.RemoteAddr().(*net.TCPAddr); !isTCP {
			return conn, nil
		}
		free, err := l.limiter.Accept(conn)
		if err == nil {
			return connlimit.Wrap(conn, free), nil
		}
		l.logger.Warn("closing a gRPC connection: the client has the maximum number of connections",
			"remote_addr", conn.RemoteAddr().String(),
			"limit", "limits.grpc_max_conns_per_client",
		)
		if closeErr := conn.Close(); closeErr != nil {
			l.logger.Warn("cannot close the gRPC connection", "error", closeErr)
		}
	}
}
