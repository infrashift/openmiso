// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"

	"github.com/infrashift/openmiso/acl"
	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

type handlerUpstreams struct {
	handlerState
}

func (s *handlerUpstreams) handleUpdateUpstreams(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	if u.Err != nil {
		return fmt.Errorf("error filling agent cache: %w", u.Err)
	}

	upstreamsSnapshot, err := snap.ToConfigSnapshotUpstreams()
	if err != nil {
		return err
	}

	switch {
	case u.CorrelationID == leafWatchID:
		leaf, ok := u.Result.(*structs.IssuedCert)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		upstreamsSnapshot.Leaf = leaf
		return nil
	case u.CorrelationID == meshConfigEntryID:
		return setUpstreamsMeshConfig(u, upstreamsSnapshot)
	case strings.HasPrefix(u.CorrelationID, "discovery-chain:"):
		return s.handleDiscoveryChain(ctx, u, snap, upstreamsSnapshot)
	case strings.HasPrefix(u.CorrelationID, upstreamPeerWatchIDPrefix):
		resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		uidString := strings.TrimPrefix(u.CorrelationID, upstreamPeerWatchIDPrefix)
		uid := UpstreamIDFromString(uidString)
		s.setPeerEndpoints(upstreamsSnapshot, &uid, resp.Nodes)
		return nil
	case strings.HasPrefix(u.CorrelationID, peerTrustBundleIDPrefix):
		resp, ok := u.Result.(*pbpeering.TrustBundleReadResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		peer := strings.TrimPrefix(u.CorrelationID, peerTrustBundleIDPrefix)
		if resp.Bundle != nil {
			upstreamsSnapshot.UpstreamPeerTrustBundles.Set(peer, resp.Bundle)
		}
		return nil
	case strings.HasPrefix(u.CorrelationID, "upstream-target:"):
		return s.handleUpstreamTarget(u, snap, upstreamsSnapshot)
	case strings.HasPrefix(u.CorrelationID, "mesh-gateway:"):
		return setMeshGatewayEndpoints(u, upstreamsSnapshot)
	default:
		return fmt.Errorf("unknown correlation ID: %s", u.CorrelationID)
	}
}

// setUpstreamsMeshConfig stores the mesh config entry. An empty response
// clears it.
func setUpstreamsMeshConfig(u UpdateEvent, us *ConfigSnapshotUpstreams) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	us.MeshConfig = nil
	if resp.Entry != nil {
		meshConf, ok := resp.Entry.(*structs.MeshConfigEntry)
		if !ok {
			return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
		}
		us.MeshConfig = meshConf
	}
	us.MeshConfigSet = true
	return nil
}

// handleDiscoveryChain stores the discovery chain of an upstream and resets
// the watches of its targets. It drops the chain of an unknown upstream.
func (s *handlerUpstreams) handleDiscoveryChain(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot, us *ConfigSnapshotUpstreams) error {
	resp, ok := u.Result.(*structs.DiscoveryChainResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	uidString := strings.TrimPrefix(u.CorrelationID, "discovery-chain:")
	uid := UpstreamIDFromString(uidString)

	known, err := knownChainUpstream(snap, &uid)
	if err != nil {
		return err
	}
	if !known {
		// The chain is not for a known explicit or implicit upstream, so
		// remove it. The watch of the chain was probably canceled.
		delete(us.DiscoveryChain, uid)
		logging.Trace(ctx, s.logger, "discovery-chain watch fired for unknown upstream", "upstream", uid)
		return nil
	}

	us.DiscoveryChain[uid] = resp.Chain
	return s.resetWatchesFromChain(ctx, &uid, resp.Chain, us)
}

// knownChainUpstream returns true if the snapshot has the upstream uid as an
// explicit or implicit upstream.
func knownChainUpstream(snap *ConfigSnapshot, uid *UpstreamID) (bool, error) {
	switch snap.Kind {
	case structs.ServiceKindAPIGateway:
		return snap.APIGateway.UpstreamsSet.hasUpstream(uid), nil
	case structs.ServiceKindIngressGateway:
		_, ok := snap.IngressGateway.UpstreamsSet[*uid]
		return ok, nil
	case structs.ServiceKindConnectProxy:
		explicit := snap.ConnectProxy.UpstreamConfig[*uid].HasLocalPortOrSocket()
		return explicit || snap.ConnectProxy.IsImplicitUpstream(uid), nil
	default:
		return false, fmt.Errorf("discovery-chain watch fired for unsupported kind: %s", snap.Kind)
	}
}

// handleUpstreamTarget stores the endpoints of an upstream target. For a
// connect proxy in transparent mode, it also updates the passthrough
// addresses of the target.
func (s *handlerUpstreams) handleUpstreamTarget(u UpdateEvent, snap *ConfigSnapshot, us *ConfigSnapshotUpstreams) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	correlationID := strings.TrimPrefix(u.CorrelationID, "upstream-target:")
	targetID, uidString, ok := strings.Cut(correlationID, ":")
	if !ok {
		return fmt.Errorf("invalid correlation id %q", u.CorrelationID)
	}
	uid := UpstreamIDFromString(uidString)

	s.logger.Debug("upstream-target watch fired",
		"correlationID", correlationID,
		"nodes", len(resp.Nodes),
	)
	if _, ok := us.WatchedUpstreamEndpoints[uid]; !ok {
		us.WatchedUpstreamEndpoints[uid] = make(map[string]structs.CheckServiceNodes)
	}
	us.WatchedUpstreamEndpoints[uid][targetID] = resp.Nodes

	// Only a connect sidecar in transparent mode has passthroughs.
	if s.kind != structs.ServiceKindConnectProxy || s.proxyCfg.Mode != structs.ProxyModeTransparent {
		return nil
	}
	setTargetPassthroughs(snap, us, &indexedTarget{upstreamID: uid, targetID: targetID}, resp.Nodes)
	return nil
}

// setTargetPassthroughs replaces the passthrough addresses of the target t
// with the addresses of the nodes that the proxy dials directly. It changes
// only the passthroughs of t, not those of the other targets of the upstream.
func setTargetPassthroughs(snap *ConfigSnapshot, us *ConfigSnapshotUpstreams, t *indexedTarget, nodes structs.CheckServiceNodes) {
	uid, targetID := t.upstreamID, t.targetID

	// Remove the old passthrough addresses and indices of this target.
	for addr := range us.PassthroughUpstreams[uid][targetID] {
		if indexed := us.PassthroughIndices[addr]; indexed.targetID == targetID && indexed.upstreamID == uid {
			delete(us.PassthroughIndices, addr)
		}
	}
	delete(us.PassthroughUpstreams[uid], targetID)

	passthroughs := make(map[string]struct{})
	for _, node := range nodes {
		if !dialedDirectly(snap, &uid, targetID, node) {
			continue
		}

		// Use an external address across a partition, a DC or a peer.
		isRemote := !snap.Locality.Matches(node.Node.Datacenter, node.Node.PartitionOrDefault()) ||
			node.Node.PeerOrEmpty() != ""
		// semscope: allow(NASA-P10-07) a passthrough needs only the address, not the port.
		csnIdx, addr, _ := node.BestAddress(isRemote)

		claim := indexedTarget{idx: csnIdx, upstreamID: uid, targetID: targetID}
		if claimPassthroughAddr(us, addr, &claim) {
			passthroughs[addr] = struct{}{}
		}
	}

	// A target without passthroughs has no entry, so that the clusters of
	// the target go away.
	if len(passthroughs) == 0 {
		if len(us.PassthroughUpstreams[uid]) == 0 {
			delete(us.PassthroughUpstreams, uid)
		}
		return
	}
	if us.PassthroughUpstreams[uid] == nil {
		us.PassthroughUpstreams[uid] = make(map[string]map[string]struct{})
	}
	us.PassthroughUpstreams[uid][targetID] = passthroughs
}

// dialedDirectly returns true if a transparent proxy dials the node of the
// target directly.
func dialedDirectly(snap *ConfigSnapshot, uid *UpstreamID, targetID string, node structs.CheckServiceNode) bool {
	if node.Service.Proxy.TransparentProxy.DialedDirectly {
		return true
	}
	// Merge the DialedDirectly field here. In agentless mode, the
	// CheckServiceNodes do not include the service-defaults and the
	// proxy-defaults, because the stream backend does not support the
	// MergeCentralConfig field yet.
	if chain := snap.ConnectProxy.DiscoveryChain[*uid]; chain != nil {
		if target := chain.Targets[targetID]; target != nil {
			return target.TransparentProxy.DialedDirectly
		}
	}
	return false
}

// claimPassthroughAddr gives the passthrough address addr to the target of
// claim, if claim has the latest index for addr. It removes the address from
// the older target. It returns false if an instance with a higher index has
// the address.
func claimPassthroughAddr(us *ConfigSnapshotUpstreams, addr string, claim *indexedTarget) bool {
	existing := us.PassthroughIndices[addr]
	if existing.idx > claim.idx {
		return false
	}

	old := us.PassthroughUpstreams[existing.upstreamID]
	delete(old[existing.targetID], addr)
	if len(old[existing.targetID]) == 0 {
		delete(old, existing.targetID)
	}
	if len(old) == 0 {
		delete(us.PassthroughUpstreams, existing.upstreamID)
	}

	us.PassthroughIndices[addr] = *claim
	return true
}

// setMeshGatewayEndpoints stores the endpoints of a mesh gateway. When the
// `CorrelationID` has no upstream ID, the event is for the local gateways.
func setMeshGatewayEndpoints(u UpdateEvent, us *ConfigSnapshotUpstreams) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	correlationID := strings.TrimPrefix(u.CorrelationID, "mesh-gateway:")
	key, uidString, ok := strings.Cut(correlationID, ":")
	if !ok {
		us.WatchedLocalGWEndpoints.Set(key, resp.Nodes)
		return nil
	}

	uid := UpstreamIDFromString(uidString)
	if _, ok := us.WatchedGatewayEndpoints[uid]; !ok {
		us.WatchedGatewayEndpoints[uid] = make(map[string]structs.CheckServiceNodes)
	}
	us.WatchedGatewayEndpoints[uid][key] = resp.Nodes
	return nil
}

func (s *handlerUpstreams) setPeerEndpoints(upstreamsSnapshot *ConfigSnapshotUpstreams, uid *UpstreamID, nodes structs.CheckServiceNodes) {
	filteredNodes := hostnameEndpoints(
		s.logger,
		GatewayKey{ /*empty so it never matches*/ },
		nodes,
	)
	if len(filteredNodes) > 0 {
		if set := upstreamsSnapshot.PeerUpstreamEndpoints.Set(*uid, filteredNodes); set {
			upstreamsSnapshot.PeerUpstreamEndpointsUseHostnames[*uid] = struct{}{}
		}
	} else {
		if set := upstreamsSnapshot.PeerUpstreamEndpoints.Set(*uid, nodes); set {
			delete(upstreamsSnapshot.PeerUpstreamEndpointsUseHostnames, *uid)
		}
	}
}

func (s *handlerUpstreams) resetWatchesFromChain(
	ctx context.Context,
	uid *UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	snap *ConfigSnapshotUpstreams,
) error {
	logging.Trace(ctx, s.logger, "resetting watches for discovery chain", "id", uid)
	if chain == nil {
		return errors.New("not possible to arrive here with no discovery chain")
	}

	initUpstreamWatchMaps(snap, uid)

	// A hash of the related resolver information can make this selective.
	// For now, reset all the watches of this upstream after each change of
	// the chain.
	//
	// TODO(rb): content hash based add/remove
	for targetID, cancelFn := range snap.WatchedUpstreams[*uid] {
		logging.Trace(ctx, s.logger, "stopping watch of target",
			"upstream", uid,
			"chain", chain.ServiceName,
			"target", targetID,
		)
		delete(snap.WatchedUpstreams[*uid], targetID)
		delete(snap.WatchedUpstreamEndpoints[*uid], targetID)
		cancelFn()
		snap.stopPeerTargetWatch(targetID)
	}

	needGateways, err := s.watchChainTargets(ctx, uid, chain, snap)
	if err != nil {
		return err
	}
	if err := s.startGatewayWatches(ctx, uid, chain, snap, needGateways); err != nil {
		return err
	}
	s.stopGatewayWatches(ctx, uid, chain, snap, needGateways)
	return nil
}

// initUpstreamWatchMaps makes the watch maps of the upstream uid.
func initUpstreamWatchMaps(snap *ConfigSnapshotUpstreams, uid *UpstreamID) {
	if _, ok := snap.WatchedUpstreams[*uid]; !ok {
		snap.WatchedUpstreams[*uid] = make(map[string]context.CancelFunc)
	}
	if _, ok := snap.WatchedUpstreamEndpoints[*uid]; !ok {
		snap.WatchedUpstreamEndpoints[*uid] = make(map[string]structs.CheckServiceNodes)
	}
	if _, ok := snap.WatchedGateways[*uid]; !ok {
		snap.WatchedGateways[*uid] = make(map[string]context.CancelFunc)
	}
	if _, ok := snap.WatchedGatewayEndpoints[*uid]; !ok {
		snap.WatchedGatewayEndpoints[*uid] = make(map[string]structs.CheckServiceNodes)
	}
}

// watchChainTargets starts a watch for each target of the chain. It returns
// the keys of the mesh gateways that the targets need.
func (s *handlerUpstreams) watchChainTargets(
	ctx context.Context,
	uid *UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	snap *ConfigSnapshotUpstreams,
) (map[string]struct{}, error) {
	needGateways := make(map[string]struct{})
	watchedChainEndpoints := false
	chainID := chain.ID()
	for _, target := range chain.Targets {
		if target.ID == chainID {
			watchedChainEndpoints = true
		}
		if err := s.watchChainTarget(ctx, uid, target, snap); err != nil {
			return nil, err
		}
		if key, ok := s.targetGatewayKey(target); ok {
			needGateways[key] = struct{}{}
		}
	}

	// If the targets of the chain do not watch all the endpoints of the
	// upstream, then make a separate watch for them. Transparent mode needs
	// this. A service A can redirect to a service B. Then the proxy must
	// associate the virtual IP of A with the discovery chain of A.
	//
	// Outside of transparent mode, only the chain target B gets a watch,
	// because A is a virtual service and gets no traffic.
	if !watchedChainEndpoints && s.proxyCfg.Mode == structs.ProxyModeTransparent {
		chainEntMeta := acl.NewEnterpriseMetaWithPartition(chain.Partition, chain.Namespace)
		opts := targetWatchOpts{
			upstreamID: *uid,
			chainID:    chainID,
			service:    chain.ServiceName,
			filter:     "",
			datacenter: chain.Datacenter,
			entMeta:    &chainEntMeta,
		}
		if err := s.watchUpstreamTarget(ctx, snap, &opts); err != nil {
			return nil, fmt.Errorf("failed to watch target %q for upstream %q: %w", chainID, uid, err)
		}
	}
	return needGateways, nil
}

// watchChainTarget starts the watch of one target of a chain. For a peer
// target in the local mesh gateway mode, it also watches the local gateways.
func (s *handlerUpstreams) watchChainTarget(
	ctx context.Context,
	uid *UpstreamID,
	target *structs.DiscoveryTarget,
	snap *ConfigSnapshotUpstreams,
) error {
	opts := targetWatchOpts{
		upstreamID: *uid,
		chainID:    target.ID,
		service:    target.Service,
		filter:     target.Subset.Filter,
		datacenter: target.Datacenter,
		peer:       target.Peer,
		entMeta:    target.GetEnterpriseMetadata(),
	}
	// Peer targets do not set the datacenter field, so use the local one.
	if opts.datacenter == "" {
		opts.datacenter = s.source.Datacenter
	}
	if err := s.watchUpstreamTarget(ctx, snap, &opts); err != nil {
		return fmt.Errorf("failed to watch target %q for upstream %q: %w", target.ID, uid, err)
	}

	if target.Peer != "" && target.MeshGateway.Mode == structs.MeshGatewayModeLocal {
		if err := s.setupWatchForLocalGWEndpoints(ctx, snap); err != nil {
			return fmt.Errorf("failed to watch local gateways for target %q: %w", target.ID, err)
		}
	}
	return nil
}

// targetGatewayKey returns the key of the mesh gateway of a target in
// another datacenter or partition. The endpoints come from the gateway
// query, but the health still comes from the query of the service.
func (s *handlerUpstreams) targetGatewayKey(target *structs.DiscoveryTarget) (string, bool) {
	if s.source.Datacenter == target.Datacenter && s.proxyID.PartitionOrDefault() == target.Partition {
		return "", false
	}

	var gk GatewayKey
	switch target.MeshGateway.Mode {
	case structs.MeshGatewayModeRemote:
		gk = GatewayKey{
			Partition:  target.Partition,
			Datacenter: target.Datacenter,
		}
	case structs.MeshGatewayModeLocal:
		gk = GatewayKey{
			Partition:  s.proxyID.PartitionOrDefault(),
			Datacenter: s.source.Datacenter,
		}
	case structs.MeshGatewayModeDefault, structs.MeshGatewayModeNone:
		// These modes use the empty key, as before.
	}
	return gk.String(), true
}

// startGatewayWatches starts a watch for each mesh gateway in needGateways
// that has no watch yet.
func (s *handlerUpstreams) startGatewayWatches(
	ctx context.Context,
	uid *UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	snap *ConfigSnapshotUpstreams,
	needGateways map[string]struct{},
) error {
	for key := range needGateways {
		if _, ok := snap.WatchedGateways[*uid][key]; ok {
			continue
		}
		gwKey := gatewayKeyFromString(key)

		logging.Trace(ctx, s.logger, "initializing watch of mesh gateway",
			"upstream", uid,
			"chain", chain.ServiceName,
			"datacenter", gwKey.Datacenter,
			"partition", gwKey.Partition,
		)

		gwCtx, cancel := context.WithCancel(ctx)
		opts := gatewayWatchOpts{
			internalServiceDump: s.dataSources.InternalServiceDump,
			notifyCh:            s.ch,
			source:              *s.source,
			token:               s.token,
			key:                 gwKey,
			upstreamID:          *uid,
		}
		if err := watchMeshGateway(gwCtx, &opts); err != nil {
			cancel()
			return err
		}

		snap.WatchedGateways[*uid][key] = cancel
	}
	return nil
}

// stopGatewayWatches stops the watch of each mesh gateway of the upstream
// that is not in needGateways.
func (s *handlerUpstreams) stopGatewayWatches(
	ctx context.Context,
	uid *UpstreamID,
	chain *structs.CompiledDiscoveryChain,
	snap *ConfigSnapshotUpstreams,
	needGateways map[string]struct{},
) {
	for key, cancelFn := range snap.WatchedGateways[*uid] {
		if _, ok := needGateways[key]; ok {
			continue
		}
		gwKey := gatewayKeyFromString(key)

		logging.Trace(ctx, s.logger, "stopping watch of mesh gateway",
			"upstream", uid,
			"chain", chain.ServiceName,
			"datacenter", gwKey.Datacenter,
			"partition", gwKey.Partition,
		)
		delete(snap.WatchedGateways[*uid], key)
		delete(snap.WatchedGatewayEndpoints[*uid], key)
		cancelFn()
	}
}

type targetWatchOpts struct {
	upstreamID UpstreamID
	chainID    string
	service    string
	filter     string
	datacenter string
	peer       string
	entMeta    *acl.EnterpriseMeta
}

func (s *handlerUpstreams) watchUpstreamTarget(ctx context.Context, snap *ConfigSnapshotUpstreams, opts *targetWatchOpts) error {
	logging.Trace(ctx, s.logger, "initializing watch of target",
		"upstream", opts.upstreamID,
		"chain", opts.service,
		"target", opts.chainID,
	)

	uid := opts.upstreamID
	correlationID := "upstream-target:" + opts.chainID + ":" + uid.String()

	if opts.peer != "" {
		uid = NewUpstreamIDFromTargetID(opts.chainID)
		correlationID = upstreamPeerWatchIDPrefix + uid.String()
	}

	// Merge, so that a nil EntMeta is not possible.
	var entMeta acl.EnterpriseMeta
	entMeta.Merge(opts.entMeta)

	// The trust bundle watch below must not use this context. Other targets
	// can use the trust bundle after this target stops.
	watchCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.Health.Notify(watchCtx, &structs.ServiceSpecificRequest{
		PeerName:   opts.peer,
		Datacenter: opts.datacenter,
		QueryOptions: structs.QueryOptions{
			Token:  s.token,
			Filter: opts.filter,
		},
		ServiceName: opts.service,
		Connect:     true,
		// Note: Identifier does not add a type prefix for a service any more,
		// because it is the default. This makes the metrics and other items
		// much cleaner.
		Source:         *s.source,
		EnterpriseMeta: entMeta,
	}, correlationID, s.ch)
	if err != nil {
		cancel()
		return err
	}
	snap.WatchedUpstreams[opts.upstreamID][opts.chainID] = cancel

	if uid.Peer == "" {
		return nil
	}

	if ok := snap.PeerUpstreamEndpoints.IsWatched(uid); !ok {
		snap.PeerUpstreamEndpoints.InitWatch(uid, cancel)
	}
	return s.watchPeerTrustBundle(ctx, snap, &uid)
}

// watchPeerTrustBundle starts the watch of the trust bundle of the peer of
// uid, if the peer has no watch yet.
func (s *handlerUpstreams) watchPeerTrustBundle(ctx context.Context, snap *ConfigSnapshotUpstreams, uid *UpstreamID) error {
	if snap.UpstreamPeerTrustBundles.IsWatched(uid.Peer) {
		return nil
	}

	peerCtx, cancel := context.WithCancel(ctx)
	if err := s.dataSources.TrustBundle.Notify(peerCtx, &cachetype.TrustBundleReadRequest{
		Request: &pbpeering.TrustBundleReadRequest{
			Name:      uid.Peer,
			Partition: uid.PartitionOrDefault(),
		},
		QueryOptions: structs.QueryOptions{Token: s.token},
	}, peerTrustBundleIDPrefix+uid.Peer, s.ch); err != nil {
		cancel()
		return fmt.Errorf("error while watching trust bundle for peer %q: %w", uid.Peer, err)
	}

	snap.UpstreamPeerTrustBundles.InitWatch(uid.Peer, cancel)
	return nil
}

type discoveryChainWatchOpts struct {
	id          UpstreamID
	name        string
	namespace   string
	partition   string
	datacenter  string
	cfg         reducedUpstreamConfig
	meshGateway structs.MeshGatewayConfig
}

func (s *handlerUpstreams) watchDiscoveryChain(ctx context.Context, snap *ConfigSnapshot, opts *discoveryChainWatchOpts) error {
	var watchedDiscoveryChains map[UpstreamID]context.CancelFunc
	switch s.kind {
	case structs.ServiceKindAPIGateway:
		watchedDiscoveryChains = snap.APIGateway.WatchedDiscoveryChains
	case structs.ServiceKindIngressGateway:
		watchedDiscoveryChains = snap.IngressGateway.WatchedDiscoveryChains
	case structs.ServiceKindConnectProxy:
		watchedDiscoveryChains = snap.ConnectProxy.WatchedDiscoveryChains
	default:
		return fmt.Errorf("unsupported kind %s", s.kind)
	}

	if _, ok := watchedDiscoveryChains[opts.id]; ok {
		return nil
	}

	chainCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.CompiledDiscoveryChain.Notify(chainCtx, &structs.DiscoveryChainRequest{
		Datacenter:             s.source.Datacenter,
		QueryOptions:           structs.QueryOptions{Token: s.token},
		Name:                   opts.name,
		EvaluateInDatacenter:   opts.datacenter,
		EvaluateInNamespace:    opts.namespace,
		EvaluateInPartition:    opts.partition,
		OverrideProtocol:       opts.cfg.Protocol,
		OverrideConnectTimeout: opts.cfg.ConnectTimeout(),
		OverrideMeshGateway:    opts.meshGateway,
	}, "discovery-chain:"+opts.id.String(), s.ch)
	if err != nil {
		cancel()
		return err
	}

	watchedDiscoveryChains[opts.id] = cancel
	return nil
}

// reducedUpstreamConfig holds the basic opaque config values. The discovery
// chain now manages them. But for backward compatibility, they still change
// the proxy config.
//
// The full-blown config is agent/xds.UpstreamConfig
type reducedUpstreamConfig struct {
	Protocol         string `mapstructure:"protocol"`
	ConnectTimeoutMs int    `mapstructure:"connect_timeout_ms"`
}

func (c *reducedUpstreamConfig) ConnectTimeout() time.Duration {
	return time.Duration(c.ConnectTimeoutMs) * time.Millisecond
}

func parseReducedUpstreamConfig(m map[string]interface{}) (reducedUpstreamConfig, error) {
	var cfg reducedUpstreamConfig
	err := mapstructure.WeakDecode(m, &cfg)
	return cfg, err
}

func (s *handlerUpstreams) setupWatchForLocalGWEndpoints(
	ctx context.Context,
	upstreams *ConfigSnapshotUpstreams,
) error {
	gk := GatewayKey{
		Partition:  s.proxyID.PartitionOrDefault(),
		Datacenter: s.source.Datacenter,
	}
	// If the watch is already initialized, do nothing.
	if upstreams.WatchedLocalGWEndpoints.IsWatched(gk.String()) {
		return nil
	}

	opts := gatewayWatchOpts{
		internalServiceDump: s.dataSources.InternalServiceDump,
		notifyCh:            s.ch,
		source:              *s.source,
		token:               s.token,
		key:                 gk,
	}
	if err := watchMeshGateway(ctx, &opts); err != nil {
		return fmt.Errorf("error while watching for local mesh gateway: %w", err)
	}
	upstreams.WatchedLocalGWEndpoints.InitWatch(gk.String(), nil)
	return nil
}
