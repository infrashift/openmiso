// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/hashicorp/serf/serf"
	"github.com/infrashift/openmiso/agent/metadata"
	"github.com/infrashift/openmiso/agent/router"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// FloodNotify lets all the waiting Flood goroutines know that some change may
// have affected them.
func (s *Server) FloodNotify() {
	s.floodLock.RLock()
	defer s.floodLock.RUnlock()

	for _, ch := range s.floodCh {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Flood is a long-running goroutine that floods servers from the LAN to the
// given global Serf instance, such as the WAN. This will exit once either of
// the Serf instances are shut down.
func (s *Server) Flood(addrFn router.FloodAddrFn, dstSerf *serf.Serf) {
	s.floodLock.Lock()
	floodCh := make(chan struct{})
	s.floodCh = append(s.floodCh, floodCh)
	s.floodLock.Unlock()

	ticker := time.NewTicker(s.config.SerfFloodInterval)
	defer ticker.Stop()
	defer func() {
		s.floodLock.Lock()
		defer s.floodLock.Unlock()

		for i, ch := range s.floodCh {
			if ch == floodCh {
				s.floodCh = append(s.floodCh[:i], s.floodCh[i+1:]...)
				return
			}
		}
		panic("flood channels out of sync")
	}()

	// semscope: allow(NASA-P10-02) the loop runs until the server stops
	for {
		select {
		case <-s.serfLAN.ShutdownCh():
			return

		case <-dstSerf.ShutdownCh():
			return

		case <-ticker.C:
			router.FloodJoins(logging.ToSlog(s.logger), addrFn, s.config.Datacenter, s.serfLAN, dstSerf)

		case <-floodCh:
			router.FloodJoins(logging.ToSlog(s.logger), addrFn, s.config.Datacenter, s.serfLAN, dstSerf)
		}

	}
}

// wanFloodAddr returns the WAN join address of a server for the flood join.
// An IPv6 address gets brackets.
func wanFloodAddr(s *metadata.Server) (string, error) {
	assert.That(s != nil, "the server must not be nil")
	if s.WanJoinPort == 0 {
		return "", fmt.Errorf("no wan join port for server: %s", s.Addr.String())
	}
	host, _, err := net.SplitHostPort(s.Addr.String())
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(s.WanJoinPort)), nil
}
