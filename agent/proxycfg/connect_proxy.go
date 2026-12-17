// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"crypto/sha1" //nolint:gosec // the hash makes a short socket path, not a security control.
	"encoding/base64"
	"fmt"
	"path"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	"github.com/infrashift/openmiso/acl"
	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/leafcert"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

type handlerConnectProxy struct {
	handlerState
}

// initialize sets up the watches needed based on current proxy registration
// state.
func (s *handlerConnectProxy) initialize(ctx context.Context) (ConfigSnapshot, error) {
	snap := newConfigSnapshotFromServiceInstance(&s.serviceInstance, &s.stateConfig)
	initConnectProxyMaps(&snap.ConnectProxy)

	if err := s.watchRootsAndLeaf(ctx); err != nil {
		return snap, err
	}
	if err := s.watchProxyPolicies(ctx); err != nil {
		return snap, err
	}
	if err := s.maybeInitializeTelemetryCollectorWatches(ctx, &snap); err != nil {
		return snap, fmt.Errorf("failed to initialize telemetry collector watches: %w", err)
	}
	if s.proxyCfg.Mode == structs.ProxyModeTransparent {
		if err := s.watchInferredUpstreams(ctx); err != nil {
			return snap, err
		}
	}

	// Watch the endpoints of all the upstreams.
	for i := range s.proxyCfg.Upstreams {
		u := s.proxyCfg.Upstreams[i]
		if err := s.watchExplicitUpstream(ctx, &snap, &u); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

// initConnectProxyMaps makes the empty maps of a connect proxy snapshot.
func initConnectProxyMaps(cp *configSnapshotConnectProxy) {
	cp.DiscoveryChain = make(map[UpstreamID]*structs.CompiledDiscoveryChain)
	cp.WatchedDiscoveryChains = make(map[UpstreamID]context.CancelFunc)
	cp.WatchedUpstreams = make(map[UpstreamID]map[string]context.CancelFunc)
	cp.WatchedUpstreamEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	cp.UpstreamPeerTrustBundles = watch.NewMap[string, *pbpeering.PeeringTrustBundle]()
	cp.WatchedGateways = make(map[UpstreamID]map[string]context.CancelFunc)
	cp.WatchedGatewayEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	cp.WatchedLocalGWEndpoints = watch.NewMap[string, structs.CheckServiceNodes]()
	cp.WatchedServiceChecks = make(map[structs.ServiceID][]structs.CheckType)
	cp.PreparedQueryEndpoints = make(map[UpstreamID]structs.CheckServiceNodes)
	cp.DestinationsUpstream = watch.NewMap[UpstreamID, *structs.ServiceConfigEntry]()
	cp.UpstreamConfig = make(map[UpstreamID]*structs.Upstream)
	cp.PassthroughUpstreams = make(map[UpstreamID]map[string]map[string]struct{})
	cp.PassthroughIndices = make(map[string]indexedTarget)
	cp.PeerUpstreamEndpoints = watch.NewMap[UpstreamID, structs.CheckServiceNodes]()
	cp.DestinationGateways = watch.NewMap[UpstreamID, structs.CheckServiceNodes]()
	cp.PeerUpstreamEndpointsUseHostnames = make(map[UpstreamID]struct{})
}

// watchRootsAndLeaf watches the CA roots, the trust bundles of the peers and
// the leaf certificate of the proxy.
func (s *handlerConnectProxy) watchRootsAndLeaf(ctx context.Context) error {
	err := s.dataSources.CARoots.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:   s.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: s.token},
		Source:       *s.source,
	}, rootsWatchID, s.ch)
	if err != nil {
		return err
	}

	err = s.dataSources.TrustBundleList.Notify(ctx, &cachetype.TrustBundleListRequest{
		Request: &pbpeering.TrustBundleListByServiceRequest{
			ServiceName: s.proxyCfg.DestinationServiceName,
			Namespace:   s.proxyID.NamespaceOrDefault(),
			Partition:   s.proxyID.PartitionOrDefault(),
		},
		QueryOptions: structs.QueryOptions{Token: s.token},
	}, peeringTrustBundlesWatchID, s.ch)
	if err != nil {
		return err
	}

	return s.dataSources.LeafCertificate.Notify(ctx, &leafcert.ConnectCALeafRequest{
		Datacenter:     s.source.Datacenter,
		Token:          s.token,
		Service:        s.proxyCfg.DestinationServiceName,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, leafWatchID, s.ch)
}

// watchProxyPolicies watches the intentions, the JWT providers, the mesh
// config entry and the HTTP checks of the proxy.
func (s *handlerConnectProxy) watchProxyPolicies(ctx context.Context) error {
	err := s.dataSources.Intentions.Notify(ctx, &structs.ServiceSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
		ServiceName:    s.proxyCfg.DestinationServiceName,
	}, intentionsWatchID, s.ch)
	if err != nil {
		return err
	}

	// Watch all the JWT providers. A watch of only the providers of the
	// intentions is possible, but there are few providers and few updates.
	err = s.dataSources.ConfigEntryList.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.JWTProvider,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(s.proxyID.PartitionOrDefault()),
	}, jwtProviderID, s.ch)
	if err != nil {
		return err
	}

	err = s.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.MeshConfig,
		Name:           structs.MeshConfigMesh,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(s.proxyID.PartitionOrDefault()),
	}, meshConfigEntryID, s.ch)
	if err != nil {
		return err
	}

	return s.dataSources.HTTPChecks.Notify(ctx, &cachetype.ServiceHTTPChecksRequest{
		ServiceID:      s.proxyCfg.DestinationServiceID,
		NodeName:       s.source.Node,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, svcChecksWatchIDPrefix+structs.ServiceIDString(s.proxyCfg.DestinationServiceID, &s.proxyID.EnterpriseMeta), s.ch)
}

// watchInferredUpstreams watches the sources of the upstreams of a
// transparent proxy: the intentions, the imported services of the peers and
// the destinations (egress points).
func (s *handlerConnectProxy) watchInferredUpstreams(ctx context.Context) error {
	err := s.dataSources.IntentionUpstreams.Notify(ctx, &structs.ServiceSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		ServiceName:    s.proxyCfg.DestinationServiceName,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, intentionUpstreamsID, s.ch)
	if err != nil {
		return err
	}
	err = s.dataSources.PeeredUpstreams.Notify(ctx, &structs.PartitionSpecificRequest{
		QueryOptions:   structs.QueryOptions{Token: s.token},
		Datacenter:     s.source.Datacenter,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, peeredUpstreamsID, s.ch)
	if err != nil {
		return err
	}
	return s.dataSources.IntentionUpstreamsDestination.Notify(ctx, &structs.ServiceSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		ServiceName:    s.proxyCfg.DestinationServiceName,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, intentionUpstreamsDestinationID, s.ch)
}

// watchExplicitUpstream stores the config of the upstream u and starts the
// watch of its endpoints.
func (s *handlerConnectProxy) watchExplicitUpstream(ctx context.Context, snap *ConfigSnapshot, u *structs.Upstream) error {
	uid := NewUpstreamID(u)

	// The defaults of a wildcard upstream apply to the centrally configured
	// upstreams.
	snap.ConnectProxy.UpstreamConfig[uid] = u
	if u.DestinationName == structs.WildcardSpecifier {
		return nil
	}
	// A synthetic upstream from the central upstream config gets no watches.
	if u.CentrallyConfigured {
		return nil
	}

	dc := s.source.Datacenter
	if u.Datacenter != "" {
		dc = u.Datacenter
	}

	switch u.DestinationType {
	case structs.UpstreamDestTypePreparedQuery:
		return s.dataSources.PreparedQuery.Notify(ctx, &structs.PreparedQueryExecuteRequest{
			Datacenter:    dc,
			QueryOptions:  structs.QueryOptions{Token: s.token, MaxAge: defaultPreparedQueryPollInterval},
			QueryIDOrName: u.DestinationName,
			Connect:       true,
			Source:        *s.source,
		}, "upstream:"+uid.String(), s.ch)
	case structs.UpstreamDestTypeService, "":
		if u.DestinationPeer != "" {
			if err := s.setupWatchesForPeeredUpstream(ctx, &snap.ConnectProxy, &uid, dc); err != nil {
				return fmt.Errorf("failed to setup watches for peered upstream %q: %w", uid.String(), err)
			}
			return nil
		}
		return s.watchUpstreamChain(ctx, u, &uid, dc)
	default:
		return fmt.Errorf("unknown upstream type: %q", u.DestinationType)
	}
}

// watchUpstreamChain watches the discovery chain of the service upstream u.
func (s *handlerConnectProxy) watchUpstreamChain(ctx context.Context, u *structs.Upstream, uid *UpstreamID, dc string) error {
	// The default partition and namespace are those of this proxy service.
	partition := s.proxyID.PartitionOrDefault()
	if u.DestinationPartition != "" {
		partition = u.DestinationPartition
	}
	ns := s.proxyID.NamespaceOrDefault()
	if u.DestinationNamespace != "" {
		ns = u.DestinationNamespace
	}

	cfg, err := parseReducedUpstreamConfig(u.Config)
	if err != nil {
		// A config typo gives only a warning. The plain discovery chain is
		// the fallback after an error, so it is safe to continue.
		s.logger.Warn("failed to parse upstream config",
			"upstream", uid.String(),
			"error", err,
		)
	}

	err = s.dataSources.CompiledDiscoveryChain.Notify(ctx, &structs.DiscoveryChainRequest{
		Datacenter:             s.source.Datacenter,
		QueryOptions:           structs.QueryOptions{Token: s.token},
		Name:                   u.DestinationName,
		EvaluateInDatacenter:   dc,
		EvaluateInNamespace:    ns,
		EvaluateInPartition:    partition,
		OverrideMeshGateway:    u.MeshGateway,
		OverrideProtocol:       cfg.Protocol,
		OverrideConnectTimeout: cfg.ConnectTimeout(),
	}, "discovery-chain:"+uid.String(), s.ch)
	if err != nil {
		return fmt.Errorf("failed to watch discovery chain for %s: %w", uid.String(), err)
	}
	return nil
}

func (s *handlerConnectProxy) setupWatchesForPeeredUpstream(
	ctx context.Context,
	snapConnectProxy *configSnapshotConnectProxy,
	uid *UpstreamID,
	dc string,
) error {
	logging.Trace(ctx, s.logger, "initializing watch of peered upstream", "upstream", uid)

	// NOTE: An upstream to a peer watches only one catalog query. So the
	// "UID" alone is enough as the map key of the peer data watches here.
	//
	// Each update of the imported services calls this function again. Start
	// the health watch only for a new upstream, and keep its cancel function,
	// so that the cleanup of the upstream stops the watch. Before, each update
	// started one more watch that nothing stopped.
	if !snapConnectProxy.PeerUpstreamEndpoints.IsWatched(*uid) {
		healthCtx, cancel := context.WithCancel(ctx)
		err := s.dataSources.Health.Notify(healthCtx, &structs.ServiceSpecificRequest{
			PeerName:   uid.Peer,
			Datacenter: dc,
			QueryOptions: structs.QueryOptions{
				Token: s.token,
			},
			ServiceName:    uid.Name,
			Connect:        true,
			Source:         *s.source,
			EnterpriseMeta: uid.EnterpriseMeta,
		}, upstreamPeerWatchIDPrefix+uid.String(), s.ch)
		if err != nil {
			cancel()
			return fmt.Errorf("failed to watch health for %s: %w", uid, err)
		}
		snapConnectProxy.PeerUpstreamEndpoints.InitWatch(*uid, cancel)
	}

	up := &handlerUpstreams{handlerState: s.handlerState}
	if err := up.watchPeerTrustBundle(ctx, &snapConnectProxy.ConfigSnapshotUpstreams, uid); err != nil {
		return err
	}

	// Always watch the endpoints of the local gateways for peer upstreams.
	// Then the time of the fetch of the wildcard upstream config is not
	// important.
	return up.setupWatchForLocalGWEndpoints(ctx, &snapConnectProxy.ConfigSnapshotUpstreams)
}

func (s *handlerConnectProxy) handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	if u.Err != nil {
		return fmt.Errorf("error filling agent cache: %w", u.Err)
	}

	switch u.CorrelationID {
	case rootsWatchID:
		roots, ok := u.Result.(*structs.IndexedCARoots)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		snap.Roots = roots
	case peeringTrustBundlesWatchID:
		resp, ok := u.Result.(*pbpeering.TrustBundleListByServiceResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		// An empty list means that no live peering gets the service. An error
		// comes in u.Err, not as an empty list. So keep the empty list, and
		// the proxy stops to trust the CA of a deleted peer.
		snap.ConnectProxy.InboundPeerTrustBundles = resp.Bundles
		snap.ConnectProxy.InboundPeerTrustBundlesSet = true
	case intentionsWatchID:
		resp, ok := u.Result.(structs.SimplifiedIntentions)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		snap.ConnectProxy.Intentions = resp
		snap.ConnectProxy.IntentionsSet = true
	case jwtProviderID:
		return setJWTProviders(u, snap)
	case peeredUpstreamsID:
		return s.handlePeeredUpstreams(ctx, u, snap)
	case intentionUpstreamsID:
		return s.handleIntentionUpstreams(ctx, u, snap)
	case intentionUpstreamsDestinationID:
		return s.handleUpstreamDestinations(ctx, u, snap)
	default:
		return s.handleUpdateByPrefix(ctx, u, snap)
	}
	return nil
}

// handleUpdateByPrefix handles the updates of the watches that have a
// prefix in their `CorrelationID`.
func (s *handlerConnectProxy) handleUpdateByPrefix(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	switch {
	case strings.HasPrefix(u.CorrelationID, DestinationConfigEntryID):
		return setDestinationConfig(u, snap)
	case strings.HasPrefix(u.CorrelationID, DestinationGatewayID):
		resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		uid := UpstreamIDFromString(strings.TrimPrefix(u.CorrelationID, DestinationGatewayID))
		snap.ConnectProxy.DestinationGateways.Set(uid, resp.Nodes)
	case strings.HasPrefix(u.CorrelationID, "upstream:"+preparedQueryIDPrefix):
		resp, ok := u.Result.(*structs.PreparedQueryExecuteResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		uid := UpstreamIDFromString(strings.TrimPrefix(u.CorrelationID, "upstream:"))
		snap.ConnectProxy.PreparedQueryEndpoints[uid] = resp.Nodes
	case strings.HasPrefix(u.CorrelationID, svcChecksWatchIDPrefix):
		resp, ok := u.Result.([]structs.CheckType)
		if !ok {
			return fmt.Errorf("invalid type for service checks response: %T, want: []structs.CheckType", u.Result)
		}
		svcID := structs.ServiceIDFromString(strings.TrimPrefix(u.CorrelationID, svcChecksWatchIDPrefix))
		snap.ConnectProxy.WatchedServiceChecks[svcID] = resp
	default:
		return (*handlerUpstreams)(s).handleUpdateUpstreams(ctx, u, snap)
	}
	return nil
}

// setJWTProviders stores the JWT provider config entries by name.
func setJWTProviders(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedConfigEntries)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	providers := make(map[string]*structs.JWTProviderConfigEntry, len(resp.Entries))
	for _, entry := range resp.Entries {
		jwtEntry, ok := entry.(*structs.JWTProviderConfigEntry)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", entry)
		}
		providers[jwtEntry.Name] = jwtEntry
	}
	snap.JWTProviders = providers
	return nil
}

// setDestinationConfig stores the service-defaults of a destination. An
// empty response means that an operator deleted the config entry. Then the
// destination gets an entry without a Destination, which the xDS code skips.
func setDestinationConfig(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	uid := UpstreamIDFromString(strings.TrimPrefix(u.CorrelationID, DestinationConfigEntryID))
	if resp.Entry == nil {
		snap.ConnectProxy.DestinationsUpstream.Set(uid, &structs.ServiceConfigEntry{
			Kind:           structs.ServiceDefaults,
			Name:           uid.Name,
			EnterpriseMeta: uid.EnterpriseMeta,
		})
		return nil
	}

	serviceConf, ok := resp.Entry.(*structs.ServiceConfigEntry)
	if !ok {
		return fmt.Errorf("invalid type for service default: %T", resp.Entry)
	}
	snap.ConnectProxy.DestinationsUpstream.Set(uid, serviceConf)
	return nil
}

// handlePeeredUpstreams starts the watches of the imported services of the
// peers, and stops the watches of the peer upstreams that are gone.
func (s *handlerConnectProxy) handlePeeredUpstreams(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedPeeredServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response %T", u.Result)
	}

	seenUpstreams := make(map[UpstreamID]struct{})
	for _, psn := range resp.Services {
		uid := NewUpstreamIDFromPeeredServiceName(psn)
		if _, ok := seenUpstreams[uid]; ok {
			continue
		}
		seenUpstreams[uid] = struct{}{}

		if err := s.setupWatchesForPeeredUpstream(ctx, &snap.ConnectProxy, &uid, s.source.Datacenter); err != nil {
			return fmt.Errorf("failed to setup watches for peered upstream %q: %w", uid.String(), err)
		}
	}
	snap.ConnectProxy.PeeredUpstreams = seenUpstreams

	cleanupPeerWatches(&snap.ConnectProxy, seenUpstreams)
	return nil
}

// cleanupPeerWatches stops the endpoint watch of each peer upstream that is
// not in the upstream config, in seenUpstreams or in a chain target. Then it
// stops the trust bundle watch of each peer that has no upstream left.
func cleanupPeerWatches(cp *configSnapshotConnectProxy, seenUpstreams map[UpstreamID]struct{}) {
	peeredChainTargets := make(map[UpstreamID]struct{})
	for _, discoChain := range cp.DiscoveryChain {
		for _, target := range discoChain.Targets {
			if target.Peer == "" {
				continue
			}
			peeredChainTargets[NewUpstreamIDFromTargetID(target.ID)] = struct{}{}
		}
	}

	validPeerNames := make(map[string]struct{})
	cp.PeerUpstreamEndpoints.ForEachKey(func(uid UpstreamID) bool {
		_, explicit := cp.UpstreamConfig[uid]
		_, imported := seenUpstreams[uid]
		_, chainTarget := peeredChainTargets[uid]
		if explicit || imported || chainTarget {
			validPeerNames[uid.Peer] = struct{}{}
			return true
		}
		cp.PeerUpstreamEndpoints.CancelWatch(uid)
		return true
	})

	cp.UpstreamPeerTrustBundles.ForEachKey(func(peerName PeerName) bool {
		if _, ok := validPeerNames[peerName]; !ok {
			cp.UpstreamPeerTrustBundles.CancelWatch(peerName)
		}
		return true
	})
}

// handleIntentionUpstreams starts the watches of the upstreams that the
// intentions infer, and removes the data of the upstreams that are gone.
func (s *handlerConnectProxy) handleIntentionUpstreams(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response %T", u.Result)
	}

	seenUpstreams := make(map[UpstreamID]struct{})
	for _, svc := range resp.Services {
		uid := NewUpstreamIDFromServiceName(svc)
		seenUpstreams[uid] = struct{}{}
		if err := s.watchIntentionUpstream(ctx, snap, svc, &uid); err != nil {
			return err
		}
	}
	snap.ConnectProxy.IntentionUpstreams = seenUpstreams

	cleanupIntentionUpstreamWatches(&snap.ConnectProxy, seenUpstreams)
	cleanupIntentionUpstreamData(&snap.ConnectProxy, seenUpstreams)
	return nil
}

// watchIntentionUpstream starts the watch of the discovery chain of the
// upstream svc that the intentions infer.
func (s *handlerConnectProxy) watchIntentionUpstream(ctx context.Context, snap *ConfigSnapshot, svc structs.ServiceName, uid *UpstreamID) error {
	cfgMap := make(map[string]interface{})
	upstream, ok := snap.ConnectProxy.UpstreamConfig[*uid]
	if ok {
		cfgMap = upstream.Config
	} else if defaults, ok := snap.ConnectProxy.UpstreamConfig[NewWildcardUID(&s.proxyID.EnterpriseMeta)]; ok {
		// Use the central upstream defaults if they exist and the upstream
		// has no config of its own. Only the upstreams of the intentions need
		// this: for the explicit upstreams, the ResolveServiceConfig endpoint
		// applies the defaults.
		upstream = defaults
		cfgMap = defaults.Config
		snap.ConnectProxy.UpstreamConfig[*uid] = defaults
	}

	cfg, err := parseReducedUpstreamConfig(cfgMap)
	if err != nil {
		// A config typo gives only a warning. The plain discovery chain is
		// the fallback after an error, so it is safe to continue.
		s.logger.Warn("failed to parse upstream config",
			"upstream", uid,
			"error", err,
		)
	}

	meshGateway := s.proxyCfg.MeshGateway
	if upstream != nil {
		meshGateway = upstream.MeshGateway
	}
	watchOpts := discoveryChainWatchOpts{
		id:          *uid,
		name:        svc.Name,
		namespace:   svc.NamespaceOrDefault(),
		partition:   svc.PartitionOrDefault(),
		datacenter:  s.source.Datacenter,
		cfg:         cfg,
		meshGateway: meshGateway,
	}
	up := &handlerUpstreams{handlerState: s.handlerState}
	if err := up.watchDiscoveryChain(ctx, snap, &watchOpts); err != nil {
		return fmt.Errorf("failed to watch discovery chain for %s: %w", uid, err)
	}
	return nil
}

// keepUpstream returns true if the cleanup of the intention upstreams must
// keep the data of uid: an explicit upstream, or an upstream in
// seenUpstreams.
func keepUpstream(cp *configSnapshotConnectProxy, seenUpstreams map[UpstreamID]struct{}, uid *UpstreamID) bool {
	if upstream, ok := cp.UpstreamConfig[*uid]; ok && !upstream.CentrallyConfigured {
		return true
	}
	_, ok := seenUpstreams[*uid]
	return ok
}

// cleanupIntentionUpstreamWatches stops the watches of the upstreams that
// keepUpstream does not keep.
func cleanupIntentionUpstreamWatches(cp *configSnapshotConnectProxy, seenUpstreams map[UpstreamID]struct{}) {
	for uid, targets := range cp.WatchedUpstreams {
		if keepUpstream(cp, seenUpstreams, &uid) {
			continue
		}
		for targetID, cancelFn := range targets {
			cancelFn()
			delete(targets, targetID)
			cp.stopPeerTargetWatch(targetID)
		}
		delete(cp.WatchedUpstreams, uid)
	}
	for uid, cancelMap := range cp.WatchedGateways {
		if keepUpstream(cp, seenUpstreams, &uid) {
			continue
		}
		for _, cancelFn := range cancelMap {
			cancelFn()
		}
		delete(cp.WatchedGateways, uid)
	}
	for uid, cancelFn := range cp.WatchedDiscoveryChains {
		if keepUpstream(cp, seenUpstreams, &uid) {
			continue
		}
		cancelFn()
		delete(cp.WatchedDiscoveryChains, uid)
	}
}

// cleanupIntentionUpstreamData removes the endpoints, the passthroughs and
// the discovery chains of the upstreams that are gone.
func cleanupIntentionUpstreamData(cp *configSnapshotConnectProxy, seenUpstreams map[UpstreamID]struct{}) {
	for uid := range cp.WatchedUpstreamEndpoints {
		if !keepUpstream(cp, seenUpstreams, &uid) {
			delete(cp.WatchedUpstreamEndpoints, uid)
		}
	}
	for uid := range cp.WatchedGatewayEndpoints {
		if !keepUpstream(cp, seenUpstreams, &uid) {
			delete(cp.WatchedGatewayEndpoints, uid)
		}
	}
	for uid := range cp.PassthroughUpstreams {
		if _, ok := seenUpstreams[uid]; !ok {
			delete(cp.PassthroughUpstreams, uid)
		}
	}
	for addr, indexed := range cp.PassthroughIndices {
		if _, ok := seenUpstreams[indexed.upstreamID]; !ok {
			delete(cp.PassthroughIndices, addr)
		}
	}

	// Clean the DiscoveryChain entries apart from WatchedDiscoveryChains. A
	// canceled discovery watch can fire after the cancel. Then its update
	// event fills the DiscoveryChain entry again, and no known watch cleans
	// it up.
	for uid := range cp.DiscoveryChain {
		if !keepUpstream(cp, seenUpstreams, &uid) {
			delete(cp.DiscoveryChain, uid)
		}
	}
}

// handleUpstreamDestinations starts the watches of the destinations that
// the intentions infer, and stops the watches of the destinations that are
// gone.
func (s *handlerConnectProxy) handleUpstreamDestinations(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response %T", u.Result)
	}

	seenUpstreams := make(map[UpstreamID]struct{})
	for _, svc := range resp.Services {
		uid := NewUpstreamIDFromServiceName(svc)
		seenUpstreams[uid] = struct{}{}
		if err := s.watchDestination(ctx, snap, svc, &uid); err != nil {
			return err
		}
	}

	cp := &snap.ConnectProxy
	cp.DestinationsUpstream.ForEachKey(func(uid UpstreamID) bool {
		if _, ok := seenUpstreams[uid]; !ok {
			cp.DestinationsUpstream.CancelWatch(uid)
		}
		return true
	})
	cp.DestinationGateways.ForEachKey(func(uid UpstreamID) bool {
		if _, ok := seenUpstreams[uid]; !ok {
			cp.DestinationGateways.CancelWatch(uid)
		}
		return true
	})
	return nil
}

// watchDestination watches the service-defaults and the terminating gateways
// of the destination svc.
func (s *handlerConnectProxy) watchDestination(ctx context.Context, snap *ConfigSnapshot, svc structs.ServiceName, uid *UpstreamID) error {
	confCtx, cancelConf := context.WithCancel(ctx)
	err := s.dataSources.ConfigEntry.Notify(confCtx, &structs.ConfigEntryQuery{
		Kind:           structs.ServiceDefaults,
		Name:           svc.Name,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: svc.EnterpriseMeta,
	}, DestinationConfigEntryID+svc.String(), s.ch)
	if err != nil {
		cancelConf()
		return err
	}
	snap.ConnectProxy.DestinationsUpstream.InitWatch(*uid, cancelConf)

	gwCtx, cancelGW := context.WithCancel(ctx)
	err = s.dataSources.ServiceGateways.Notify(gwCtx, &structs.ServiceSpecificRequest{
		ServiceName:    svc.Name,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: svc.EnterpriseMeta,
		ServiceKind:    structs.ServiceKindTerminatingGateway,
	}, DestinationGatewayID+svc.String(), s.ch)
	if err != nil {
		cancelGW()
		return err
	}
	snap.ConnectProxy.DestinationGateways.InitWatch(*uid, cancelGW)
	return nil
}

// telemetryCollectorConfig holds the basic opaque config values that send
// telemetry to a Consul telemetry collector.
type telemetryCollectorConfig struct {
	// TelemetryCollectorBindSocketDir is the directory of a unix socket.
	// Envoy sends its metrics to this socket, and from there they go to the
	// Consul Telemetry collector.
	TelemetryCollectorBindSocketDir string `mapstructure:"envoy_telemetry_collector_bind_socket_dir"`
}

func parseTelemetryCollectorConfig(m map[string]interface{}) (telemetryCollectorConfig, error) {
	var cfg telemetryCollectorConfig
	err := mapstructure.WeakDecode(m, &cfg)
	if err != nil {
		return cfg, fmt.Errorf("failed to decode: %w", err)
	}

	return cfg, nil
}

// maybeInitializeTelemetryCollectorWatches starts a synthetic upstream and a
// discovery chain watch for the Consul telemetry collector. It does this only
// if the proxy registration enables the telemetry collection.
func (s *handlerConnectProxy) maybeInitializeTelemetryCollectorWatches(ctx context.Context, snap *ConfigSnapshot) error {
	cfg, err := parseTelemetryCollectorConfig(s.proxyCfg.Config)
	if err != nil {
		s.logger.Error("failed to parse connect.proxy.config", "error", err)
	}

	if cfg.TelemetryCollectorBindSocketDir == "" {
		// telemetry collection is not enabled, return early.
		return nil
	}

	// The path includes the proxy ID. Then each proxy on a host has its own
	// path for its telemetry data.
	id := s.proxyID.NamespaceOrDefault() + "_" + s.proxyID.ID

	// The maximum length of a UNIX domain socket path is 108. So a hash of
	// the compound ID limits the length of the socket path.
	// The hash only makes the path short. It is not a security control, and
	// another hash changes the socket path of each proxy.
	sum := sha1.Sum([]byte(id)) //nolint:gosec // the hash makes a short path, not a security control.
	hash := base64.RawURLEncoding.EncodeToString(sum[:])
	sockPath := path.Join(cfg.TelemetryCollectorBindSocketDir, hash+".sock")

	upstream := structs.Upstream{
		DestinationNamespace: acl.DefaultNamespaceName,
		DestinationPartition: s.proxyID.PartitionOrDefault(),
		DestinationName:      api.TelemetryCollectorName,
		LocalBindSocketPath:  sockPath,
		Config: map[string]interface{}{
			protocolConfigKey: protocolGRPC,
		},
	}
	uid := NewUpstreamID(&upstream)
	snap.ConnectProxy.UpstreamConfig[uid] = &upstream

	err = s.dataSources.CompiledDiscoveryChain.Notify(ctx, &structs.DiscoveryChainRequest{
		Datacenter:           s.source.Datacenter,
		QueryOptions:         structs.QueryOptions{Token: s.token},
		Name:                 upstream.DestinationName,
		EvaluateInDatacenter: s.source.Datacenter,
		EvaluateInNamespace:  uid.NamespaceOrDefault(),
		EvaluateInPartition:  uid.PartitionOrDefault(),
	}, "discovery-chain:"+uid.String(), s.ch)
	if err != nil {
		return fmt.Errorf("failed to watch discovery chain for %s: %w", uid.String(), err)
	}
	return nil
}
