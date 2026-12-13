// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"fmt"

	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
)

type discoChainTargets struct {
	baseClusterName string
	targets         []targetInfo
	failover        bool
	failoverPolicy  structs.ServiceResolverFailoverPolicy
}

type targetInfo struct {
	TargetID   string
	TLSContext *envoy_tls_v3.UpstreamTlsContext
	// Region is the region from the failover target's Locality. nil means the
	// target is in the local Consul cluster.
	Region *string
}

type discoChainTargetGroup struct {
	Targets     []targetInfo
	ClusterName string
}

func (ft *discoChainTargets) groupedTargets() ([]discoChainTargetGroup, error) {
	var targetGroups []discoChainTargetGroup

	if !ft.failover {
		targetGroups = append(targetGroups, discoChainTargetGroup{
			ClusterName: ft.baseClusterName,
			Targets:     ft.targets,
		})
		return targetGroups, nil
	}

	switch ft.failoverPolicy.Mode {
	case "sequential", "":
		return ft.sequential()
	case "order-by-locality":
		return ft.orderByLocality()
	default:
		return targetGroups, fmt.Errorf("unexpected failover policy")
	}
}

func (s *ResourceGenerator) mapDiscoChainTargets(cfgSnap *proxycfg.ConfigSnapshot, chain *structs.CompiledDiscoveryChain, node *structs.DiscoveryGraphNode, protocol string, forMeshGateway bool) (discoChainTargets, error) {
	failoverTargets := discoChainTargets{}

	if node.Resolver == nil {
		return discoChainTargets{}, fmt.Errorf("impossible to process a non-resolver node")
	}

	primaryTargetID := node.Resolver.Target
	upstreamsSnapshot, err := cfgSnap.ToConfigSnapshotUpstreams()
	if err != nil && !forMeshGateway {
		return discoChainTargets{}, err
	}

	failoverTargets.baseClusterName = s.getTargetClusterName(upstreamsSnapshot, chain, primaryTargetID, forMeshGateway, false)

	tids := []string{primaryTargetID}
	failover := node.Resolver.Failover
	if failover != nil && !forMeshGateway {
		tids = append(tids, failover.Targets...)
		failoverTargets.failover = true
		if failover.Policy != nil {
			failoverTargets.failoverPolicy = *failover.Policy
		}
	}

	for _, tid := range tids {
		ti := targetInfo{TargetID: tid}
		if forMeshGateway && !structs.IsProtocolHTTPLike(protocol) {
			// We start TLS only for an L7 proxy.
			failoverTargets.targets = append(failoverTargets.targets, ti)
			continue
		}
		ok, err := s.setTargetTLS(cfgSnap, upstreamsSnapshot, chain.Targets[tid], &ti)
		if err != nil {
			return failoverTargets, err
		}
		if ok {
			failoverTargets.targets = append(failoverTargets.targets, ti)
		}
	}

	return failoverTargets, nil
}

// setTargetTLS sets the TLS context of a target. It returns false when there
// is no metadata for a peer target. Then the caller skips the target.
func (s *ResourceGenerator) setTargetTLS(
	cfgSnap *proxycfg.ConfigSnapshot,
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams,
	target *structs.DiscoveryTarget,
	ti *targetInfo,
) (bool, error) {
	var sni, rootPEMs string
	var spiffeIDs []string
	targetUID := proxycfg.NewUpstreamIDFromTargetID(ti.TargetID)
	if targetUID.Peer != "" {
		// semscope: allow(NASA-P10-07) without a trust bundle, there are no root PEMs
		tbs, _ := upstreamsSnapshot.UpstreamPeerTrustBundles.Get(targetUID.Peer)
		rootPEMs = tbs.ConcatenatedRootPEMs()

		peerMeta, found := upstreamsSnapshot.UpstreamPeerMeta(targetUID)
		if !found {
			s.Logger.Warn("failed to fetch upstream peering metadata", "target", targetUID)
			return false, nil
		}
		sni = peerMeta.PrimarySNI()
		spiffeIDs = peerMeta.SpiffeID
		region := target.Locality.GetRegion()
		ti.Region = &region
	} else {
		sni = target.SNI
		rootPEMs = cfgSnap.RootPEMs()
		spiffeIDs = []string{connect.SpiffeIDService{
			Host:       cfgSnap.Roots.TrustDomain,
			Namespace:  target.Namespace,
			Partition:  target.Partition,
			Datacenter: target.Datacenter,
			Service:    target.Service,
		}.URI().String()}
	}
	commonTLSContext := makeCommonTLSContext(
		cfgSnap.Leaf(),
		rootPEMs,
		makeTLSParametersFromProxyTLSConfig(cfgSnap.MeshConfigTLSOutgoing()),
	)

	err := injectSANMatcher(commonTLSContext, spiffeIDs...)
	if err != nil {
		return false, fmt.Errorf("failed to inject SAN matcher rules for cluster %q: %w", sni, err)
	}

	ti.TLSContext = &envoy_tls_v3.UpstreamTlsContext{
		CommonTlsContext: commonTLSContext,
		Sni:              sni,
	}
	return true, nil
}

func (ft *discoChainTargets) sequential() ([]discoChainTargetGroup, error) {
	targetGroups := make([]discoChainTargetGroup, 0, len(ft.targets))
	for i, t := range ft.targets {
		targetGroups = append(targetGroups, discoChainTargetGroup{
			ClusterName: fmt.Sprintf("%s%d~%s", xdscommon.FailoverClusterNamePrefix, i, ft.baseClusterName),
			Targets:     []targetInfo{t},
		})
	}
	return targetGroups, nil
}
