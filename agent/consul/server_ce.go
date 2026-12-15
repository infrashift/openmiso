// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-multierror"
	"github.com/hashicorp/serf/coordinate"
	"github.com/hashicorp/serf/serf"
	"google.golang.org/grpc"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/reporting"
	"github.com/infrashift/openmiso/agent/metadata"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
)

// runEnterpriseRateLimiterConfigEntryController start the rate limiter config controller
func (s *Server) runEnterpriseRateLimiterConfigEntryController() error {
	return nil
}

func (s *Server) registerEnterpriseGRPCServices(deps Deps, srv *grpc.Server) {}

func (s *Server) enterpriseValidateJoinWAN() error {
	return nil // no-op
}

// JoinLAN joins the server to the LAN gossip pool of the datacenter. Each
// target address is the Serf LAN address of a node in the datacenter.
func (s *Server) JoinLAN(addrs []string, entMeta *acl.EnterpriseMeta) (int, error) {
	pool, err := s.lanPoolOf(entMeta.PartitionOrDefault())
	if err != nil {
		return 0, err
	}
	return pool.Join(addrs, true)
}

// removeFailedNode is used to remove a failed node from the cluster
//
// If node is empty, it removes only wanNode from the WAN.
func (s *Server) removeFailedNode(
	removeFn func(*serf.Serf, string) error,
	node, wanNode string,
	entMeta *acl.EnterpriseMeta,
) error {
	maybeRemove := func(s *serf.Serf, node string) (bool, error) {
		if !isSerfMember(s, node) {
			return false, nil
		}
		return true, removeFn(s, node)
	}

	foundAny := false

	var merr error

	if node != "" {
		pool, err := s.lanPoolOf(entMeta.PartitionOrDefault())
		if err != nil {
			return err
		}
		if found, err := maybeRemove(pool, node); err != nil {
			merr = multierror.Append(merr, fmt.Errorf("could not remove failed node from LAN: %w", err))
		} else if found {
			foundAny = true
		}
	}

	if s.serfWAN != nil {
		if found, err := maybeRemove(s.serfWAN, wanNode); err != nil {
			merr = multierror.Append(merr, fmt.Errorf("could not remove failed node from WAN: %w", err))
		} else if found {
			foundAny = true
		}
	}

	if merr != nil {
		return merr
	}

	if !foundAny {
		return fmt.Errorf("agent: No node found with name '%s'", node)
	}

	return nil
}

// lanPoolAllMembers only returns our own segment or partition's members, because
// CE servers can't be in multiple segments or partitions.
func (s *Server) lanPoolAllMembers() ([]serf.Member, error) {
	return s.LANMembersInAgentPartition(), nil
}

// LANMembers returns the LAN members for one of:
//
// - the requested partition
// - the requested segment
// - all segments
//
// This is limited to segments and partitions that the node is a member of.
func (s *Server) LANMembers(filter LANMemberFilter) ([]serf.Member, error) {
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	if filter.Segment != "" {
		return nil, structs.ErrSegmentsNotSupported
	}
	pool, err := s.lanPoolOf(filter.PartitionOrDefault())
	if err != nil {
		return nil, err
	}
	return pool.Members(), nil
}

func (s *Server) GetMatchingLANCoordinate(_, _ string) (*coordinate.Coordinate, error) {
	return s.serfLAN.GetCoordinate()
}

func (s *Server) addEnterpriseLANCoordinates(cs lib.CoordinateSet) error {
	return nil
}

func (s *Server) LANSendUserEvent(name string, payload []byte, coalesce bool) error {
	err := s.serfLAN.UserEvent(name, payload, coalesce)
	if err != nil {
		return fmt.Errorf("error broadcasting event: %w", err)
	}
	return nil
}

func (s *Server) DoWithLANSerfs(
	fn func(name, poolKind string, pool *serf.Serf) error,
	errorFn func(name, poolKind string, err error) error,
) error {
	if errorFn == nil {
		errorFn = func(_, _ string, err error) error { return err }
	}
	err := fn("", "", s.serfLAN)
	if err != nil {
		return errorFn("", "", err)
	}
	for name, pool := range s.partitionPools() {
		if err := fn(name, PoolKindPartition, pool); err != nil {
			if wrapped := errorFn(name, PoolKindPartition, err); wrapped != nil {
				return wrapped
			}
		}
	}
	return nil
}

// reconcile is used to reconcile the differences between Serf membership and
// what is reflected in our strongly consistent store. Mainly we need to ensure
// all live nodes are registered, all failed nodes are marked as such, and all
// left nodes are deregistered.
func (s *Server) reconcile() (err error) {
	defer metrics.MeasureSince([]string{"leader", "reconcile"}, time.Now())

	if err := s.reconcilePool(s.serfLAN, ""); err != nil {
		return err
	}
	for name, pool := range s.partitionPools() {
		if err := s.reconcilePool(pool, name); err != nil {
			return err
		}
	}
	return nil
}

// reconcilePool reconciles the members of the LAN pool of partition with
// the catalog of the partition. Then it reaps the nodes of the partition
// that are not in the pool.
func (s *Server) reconcilePool(pool *serf.Serf, partition string) error {
	knownMembers := make(map[string]struct{})
	for _, member := range pool.Members() {
		if !reconcilablePoolMember(member, partition) {
			continue
		}
		if err := s.reconcileMember(member); err != nil {
			return err
		}
		knownMembers[strings.ToLower(member.Name)] = struct{}{}
	}

	// Reconcile any members that have been reaped while we were not the
	// leader.
	return s.reconcileReaped(knownMembers, structs.NodeEnterpriseMetaInPartition(partition))
}

// reconcilablePoolMember tells if the leader puts member of the pool of
// partition into the catalog. The servers are only in the catalog of the
// default partition. A member must be in the partition of its pool.
func reconcilablePoolMember(member serf.Member, partition string) bool {
	if acl.IsDefaultPartition(partition) {
		return acl.IsDefaultPartition(member.Tags["ap"])
	}
	if member.Tags["role"] == metadata.ServerRole {
		return false
	}
	return acl.EqualPartitions(member.Tags["ap"], partition)
}

func (s *Server) addEnterpriseStats(stats map[string]map[string]string) {
	// no-op
}

// getSerfMemberEnterpriseMeta gives the partition of member from its ap
// tag. A member with no ap tag is in the default partition (ADR-0025 step
// 6).
func getSerfMemberEnterpriseMeta(member serf.Member) *acl.EnterpriseMeta {
	return structs.NodeEnterpriseMetaInPartition(member.Tags["ap"])
}

func addSerfMetricsLabels(conf *serf.Config, wan bool, segment string, partition string, areaID string) {
	conf.MetricLabels = []metrics.Label{}

	networkMetric := metrics.Label{
		Name: "network",
	}
	if wan {
		networkMetric.Value = "wan"
	} else {
		networkMetric.Value = "lan"
	}

	conf.MetricLabels = append(conf.MetricLabels, networkMetric)
}

func (s *Server) updateReportingConfig(config ReloadableConfig) {
	// no-op
}

func getEnterpriseReportingDeps(deps Deps) reporting.EntDeps {
	// no-op
	return reporting.EntDeps{}
}
