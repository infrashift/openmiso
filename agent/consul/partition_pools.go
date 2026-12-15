// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/hashicorp/serf/serf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/metadata"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/logging"
)

// partitionPoolRetryWait is the time that the pool routine waits after an
// error.
const partitionPoolRetryWait = 5 * time.Second

// lanPool is the LAN gossip pool of a partition other than default on a
// server (ADR-0025 step 6).
type lanPool struct {
	serf    *serf.Serf
	eventCh chan serf.Event
	stopCh  chan struct{}
}

// partitionSerfSnapshot gives the snapshot path of the pool of partition,
// relative to the data directory.
func partitionSerfSnapshot(partition string) string {
	return "serf/local-partition-" + partition + ".snapshot"
}

// runPartitionPools starts the pool of each partition that has no delete
// request and no DisableGossip, and stops the other pools. Each server
// runs it, not only the leader. It returns when the server shuts down.
func (s *Server) runPartitionPools() {
	logger := s.loggers.Named(logging.Partition)
	// semscope: allow(NASA-P10-02) the loop runs until the server stops
	for {
		ws := memdb.NewWatchSet()
		st := s.fsm.State()
		_, parts, err := st.PartitionList(ws)
		if err != nil {
			logger.Warn("cannot list the partitions", "error", err)
			select {
			case <-s.shutdownCh:
				return
			case <-time.After(partitionPoolRetryWait):
			}
			continue
		}
		s.reconcilePartitionPools(parts)
		ws.Add(st.AbandonCh())
		ws.Add(s.shutdownCh)
		// Without a timeout channel, Watch returns only after a change.
		if timedOut := ws.Watch(nil); timedOut {
			logger.Debug("the partition watch ended without a change")
		}
		select {
		case <-s.shutdownCh:
			return
		default:
		}
	}
}

// wantedPartitionPools gives the partitions that need a pool.
func wantedPartitionPools(parts []*structs.Partition) map[string]bool {
	wanted := make(map[string]bool, len(parts))
	for _, p := range parts {
		if acl.IsDefaultPartition(p.Name) || p.IsDeleted() || p.DisableGossip {
			continue
		}
		wanted[p.Name] = true
	}
	return wanted
}

// reconcilePartitionPools starts and stops the pools to match parts.
func (s *Server) reconcilePartitionPools(parts []*structs.Partition) {
	logger := s.loggers.Named(logging.Partition)
	wanted := wantedPartitionPools(parts)

	s.lanPoolsLock.Lock()
	defer s.lanPoolsLock.Unlock()
	if s.lanPoolsClosed {
		return
	}
	for name, pool := range s.lanPools {
		if wanted[name] {
			continue
		}
		stopLANPool(logger, name, pool)
		delete(s.lanPools, name)
	}
	for name := range wanted {
		if _, ok := s.lanPools[name]; ok {
			continue
		}
		pool, err := s.startPartitionPool(name)
		if err != nil {
			logger.Error("cannot start the gossip pool of the partition", "partition", name, "error", err)
			continue
		}
		s.lanPools[name] = pool
		logger.Info("started the gossip pool of the partition", "partition", name)
	}
}

// startPartitionPool makes the pool of partition on the LAN port, and
// starts its event loop and its join loop.
func (s *Server) startPartitionPool(partition string) (*lanPool, error) {
	assert.That(!acl.IsDefaultPartition(partition), "the default partition uses serfLAN")
	conf := partitionSerfConfig(s.config.SerfLANConfig)
	pool := &lanPool{
		eventCh: make(chan serf.Event, serfEventChSize),
		stopCh:  make(chan struct{}),
	}
	cluster, _, err := s.setupSerf(setupSerfOptions{
		Config:       conf,
		EventCh:      pool.eventCh,
		SnapshotPath: partitionSerfSnapshot(partition),
		Listener:     s.Listener,
		Partition:    partition,
	})
	if err != nil {
		return nil, err
	}
	pool.serf = cluster
	go s.partitionEventLoop(partition, pool)
	go s.partitionJoinLoop(partition, pool)
	return pool, nil
}

// partitionSerfConfig gives the serf configuration of the pool of a
// partition: a CloneSerfLANConfig of base. The copy shares the keyring, so
// a key change applies to each pool of the server. It has no keyring file,
// because the pool of default writes it.
func partitionSerfConfig(base *serf.Config) *serf.Config {
	assert.That(base != nil && base.MemberlistConfig != nil, "the LAN serf configuration must be set")
	conf := CloneSerfLANConfig(base)
	conf.KeyringFile = ""
	return conf
}

// stopLANPool leaves and shuts down the pool. The route of the pool
// leaves the LAN mux.
func stopLANPool(logger *slog.Logger, partition string, pool *lanPool) {
	close(pool.stopCh)
	if err := pool.serf.Leave(); err != nil {
		logger.Warn("cannot leave the gossip pool of the partition", "partition", partition, "error", err)
	}
	if err := pool.serf.Shutdown(); err != nil {
		logger.Warn("cannot stop the gossip pool of the partition", "partition", partition, "error", err)
	}
	logger.Info("stopped the gossip pool of the partition", "partition", partition)
}

// shutdownPartitionPools stops each pool. After it, the pool routine
// starts no pool.
func (s *Server) shutdownPartitionPools() {
	logger := s.loggers.Named(logging.Partition)
	s.lanPoolsLock.Lock()
	defer s.lanPoolsLock.Unlock()
	s.lanPoolsClosed = true
	for name, pool := range s.lanPools {
		close(pool.stopCh)
		if err := pool.serf.Shutdown(); err != nil {
			logger.Warn("cannot stop the gossip pool of the partition", "partition", name, "error", err)
		}
		delete(s.lanPools, name)
	}
}

// partitionEventLoop handles the events of the pool of partition.
func (s *Server) partitionEventLoop(partition string, pool *lanPool) {
	// semscope: allow(NASA-P10-02) the loop runs until the pool stops
	for {
		select {
		case <-pool.stopCh:
			return
		case <-s.shutdownCh:
			return
		case e := <-pool.eventCh:
			s.handlePartitionEvent(partition, e)
		}
	}
}

// handlePartitionEvent handles one event of the pool of partition. The
// leader puts the members that are not servers into the catalog of the
// partition.
func (s *Server) handlePartitionEvent(partition string, e serf.Event) {
	switch ev := e.(type) {
	case serf.UserEvent:
		s.localEvent(ev)
	case serf.MemberEvent:
		members := make([]serf.Member, 0, len(ev.Members))
		for _, m := range ev.Members {
			if reconcilablePoolMember(m, partition) {
				members = append(members, m)
			}
		}
		ev.Members = members
		s.localMemberEvent(ev)
	default:
		s.logger.Debug("gossip event of a partition", "partition", partition, "event", e.EventType().String())
	}
}

// partitionJoinLoop joins the pool of partition to the same pool on each
// server of the datacenter. It finds the servers in the pool of default.
func (s *Server) partitionJoinLoop(partition string, pool *lanPool) {
	ticker := time.NewTicker(s.config.SerfFloodInterval)
	defer ticker.Stop()
	s.joinPartitionServers(partition, pool.serf)
	// semscope: allow(NASA-P10-02) the loop runs until the pool stops
	for {
		select {
		case <-pool.stopCh:
			return
		case <-s.shutdownCh:
			return
		case <-ticker.C:
			s.joinPartitionServers(partition, pool.serf)
		}
	}
}

// joinPartitionServers joins dst to each live server of the pool of
// default that dst does not have. Each server uses one LAN port for all
// its pools.
func (s *Server) joinPartitionServers(partition string, dst *serf.Serf) {
	known := make(map[string]bool)
	for _, m := range dst.Members() {
		known[m.Name] = true
	}
	for _, m := range s.serfLAN.Members() {
		if m.Status != serf.StatusAlive || known[m.Name] {
			continue
		}
		if isServer, srv := metadata.IsConsulServer(m); !isServer || srv == nil {
			continue
		}
		addr := net.JoinHostPort(m.Addr.String(), strconv.Itoa(int(m.Port)))
		if _, err := dst.Join([]string{addr}, true); err != nil {
			s.logger.Debug("cannot join a server to the gossip pool of the partition",
				"partition", partition, "server", m.Name, "address", addr, "error", err)
		}
	}
}

// lanPoolOf gives the LAN pool of partition. The default partition gives
// serfLAN. It gives ErrPartitionNotFound when the partition has no pool:
// it does not exist, it has a delete request, or it has DisableGossip.
func (s *Server) lanPoolOf(partition string) (*serf.Serf, error) {
	if acl.IsDefaultPartition(partition) {
		return s.serfLAN, nil
	}
	name := acl.NormalizePartition(partition)
	s.lanPoolsLock.RLock()
	defer s.lanPoolsLock.RUnlock()
	if pool, ok := s.lanPools[name]; ok {
		return pool.serf, nil
	}
	return nil, fmt.Errorf("%w: the servers have no gossip pool for the partition %q", acl.ErrPartitionNotFound, name)
}

// partitionPools gives the name and the pool of each partition pool, in no
// order.
func (s *Server) partitionPools() map[string]*serf.Serf {
	s.lanPoolsLock.RLock()
	defer s.lanPoolsLock.RUnlock()
	pools := make(map[string]*serf.Serf, len(s.lanPools))
	for name, pool := range s.lanPools {
		pools[name] = pool.serf
	}
	return pools
}
