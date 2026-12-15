// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/hashicorp/serf/serf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/pool"
	"github.com/infrashift/openmiso/agent/structs"
)

type EnterpriseServer struct{}

func (s *Server) initEnterprise(_ Deps) error {
	return nil
}

func (s *Server) startEnterprise() error {
	return nil
}

func (s *Server) handleEnterpriseUserEvents(event serf.UserEvent) bool {
	return false
}

func (s *Server) handleEnterpriseRPCConn(rtype pool.RPCType, conn net.Conn, isTLS bool) bool {
	return false
}

func (s *Server) handleEnterpriseNativeTLSConn(alpnProto string, conn net.Conn) bool {
	return false
}

// handleEnterpriseLeave leaves the LAN pool of each partition (ADR-0025
// step 6).
func (s *Server) handleEnterpriseLeave() {
	for name, pool := range s.partitionPools() {
		if err := pool.Leave(); err != nil {
			s.logger.Error("failed to leave the LAN pool of the partition", "partition", name, "error", err)
		}
	}
}

// establishEnterpriseLeadership starts the namespace replication in a
// secondary datacenter (ADR-0024).
func (s *Server) establishEnterpriseLeadership(ctx context.Context) error {
	s.startNamespaceReplication(ctx)
	return nil
}

// revokeEnterpriseLeadership stops the namespace replication.
func (s *Server) revokeEnterpriseLeadership() error {
	s.stopNamespaceReplication()
	return nil
}

func (s *Server) validateEnterpriseRequest(entMeta *acl.EnterpriseMeta, write bool) error {
	return nil
}

func (s *Server) validateEnterpriseIntentionPartition(partition string) error {
	if partition == "" {
		return nil
	} else if strings.ToLower(partition) == "default" {
		return nil
	}

	// No special handling for wildcard partitions as they are pointless in CE.

	return errors.New("partitions are not supported yet")
}

// validateEnterpriseIntentionNamespace refuses an invalid namespace name in
// an intention, and the wildcard when wildcardOK is false (ADR-0024).
func (s *Server) validateEnterpriseIntentionNamespace(ns string, wildcardOK bool) error {
	return structs.ValidateIntentionNamespace(ns, wildcardOK)
}

// setupSerfLAN is used to setup and initialize a Serf for the LAN
func (s *Server) setupSerfLAN(config *Config) error {
	var err error
	// Initialize the LAN Serf for the default network segment.
	s.serfLAN, _, err = s.setupSerf(setupSerfOptions{
		Config:       config.SerfLANConfig,
		EventCh:      s.eventChLAN,
		SnapshotPath: serfLANSnapshot,
		Listener:     s.Listener,
		WAN:          false,
		Segment:      "",
		Partition:    "",
	})
	if err != nil {
		return err
	}
	return nil
}

func (s *Server) shutdownSerfLAN() {
	s.shutdownPartitionPools()
	if s.serfLAN != nil {
		s.serfLAN.Shutdown()
	}
	if s.lanMux != nil {
		if err := s.lanMux.Shutdown(); err != nil {
			s.logger.Warn("cannot stop the LAN gossip transport", "error", err)
		}
	}
}

// addEnterpriseSerfTags sets the ap tag of a member in a partition other
// than default (ADR-0025 step 6).
func addEnterpriseSerfTags(tags map[string]string, entMeta *acl.EnterpriseMeta) {
	if entMeta == nil || acl.IsDefaultPartition(entMeta.PartitionOrEmpty()) {
		return
	}
	tags["ap"] = acl.NormalizePartition(entMeta.PartitionOrEmpty())
}
