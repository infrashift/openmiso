// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"context"
	"errors"
	"testing"
	"time"

	envoy_discovery_v3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// recvOnlyStream returns requests from a channel, and an error when the
// channel closes.
type recvOnlyStream struct {
	ADSDeltaStream
	reqs chan *envoy_discovery_v3.DeltaDiscoveryRequest
}

func (s *recvOnlyStream) Recv() (*envoy_discovery_v3.DeltaDiscoveryRequest, error) {
	req, ok := <-s.reqs
	if !ok {
		return nil, errors.New("stream closed")
	}
	return req, nil
}

func (s *recvOnlyStream) Context() context.Context { return context.Background() }

// TestRecvDeltaRequests_Done checks that the receive goroutine returns when
// processDelta stops, also when it waits to send a request.
func TestRecvDeltaRequests_Done(t *testing.T) {
	t.Parallel()

	srv := &Server{Logger: logging.ToSlog(testutil.Logger(t))}
	stream := &recvOnlyStream{reqs: make(chan *envoy_discovery_v3.DeltaDiscoveryRequest, 1)}
	stream.reqs <- &envoy_discovery_v3.DeltaDiscoveryRequest{}

	reqCh := make(chan *envoy_discovery_v3.DeltaDiscoveryRequest)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		srv.recvDeltaRequests(stream, reqCh, done)
		close(finished)
	}()

	// Nothing reads reqCh, so the goroutine waits to send the request.
	time.Sleep(20 * time.Millisecond)
	close(done)

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the receive goroutine did not return")
	}
}

// TestRecvDeltaRequests_RecvError checks that a Recv error closes reqCh.
func TestRecvDeltaRequests_RecvError(t *testing.T) {
	t.Parallel()

	srv := &Server{Logger: logging.ToSlog(testutil.Logger(t))}
	stream := &recvOnlyStream{reqs: make(chan *envoy_discovery_v3.DeltaDiscoveryRequest)}
	close(stream.reqs)

	reqCh := make(chan *envoy_discovery_v3.DeltaDiscoveryRequest)
	go srv.recvDeltaRequests(stream, reqCh, make(chan struct{}))

	select {
	case _, ok := <-reqCh:
		require.False(t, ok, "reqCh must close")
	case <-time.After(5 * time.Second):
		t.Fatal("reqCh did not close")
	}
}
