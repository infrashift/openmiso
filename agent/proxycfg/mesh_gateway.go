// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/infrashift/openmiso/acl"

	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/leafcert"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/maps"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

type handlerMeshGateway struct {
	handlerState
}

// initialize sets up the watches needed based on the current mesh gateway registration
func (s *handlerMeshGateway) initialize(ctx context.Context) (ConfigSnapshot, error) {
	snap := newConfigSnapshotFromServiceInstance(&s.serviceInstance, &s.stateConfig)
	snap.MeshGateway.WatchedLocalServers = watch.NewMap[string, structs.CheckServiceNodes]()

	if err := s.watchMeshBasics(ctx); err != nil {
		return snap, err
	}
	if s.proxyID.InDefaultPartition() {
		if err := s.initializeCrossDCWatches(ctx, &snap); err != nil {
			return snap, err
		}
	}
	if err := s.initializeEntWatches(ctx); err != nil {
		return snap, err
	}
	if err := s.watchMeshConfigs(ctx); err != nil {
		return snap, err
	}

	initMeshGatewayMaps(&snap.MeshGateway)
	return snap, nil
}

// initMeshGatewayMaps makes the empty maps of a mesh gateway snapshot. The
// map of the service resolvers needs no init, because each update makes it
// again.
func initMeshGatewayMaps(mg *configSnapshotMeshGateway) {
	mg.WatchedServices = make(map[structs.ServiceName]context.CancelFunc)
	mg.WatchedGateways = make(map[string]context.CancelFunc)
	mg.ServiceGroups = make(map[structs.ServiceName]structs.CheckServiceNodes)
	mg.GatewayGroups = make(map[string]structs.CheckServiceNodes)
	mg.ServiceResolvers = make(map[structs.ServiceName]*structs.ServiceResolverConfigEntry)
	mg.HostnameDatacenters = make(map[string]structs.CheckServiceNodes)
	mg.ExportedServicesWithPeers = make(map[structs.ServiceName][]string)
	mg.DiscoveryChain = make(map[structs.ServiceName]*structs.CompiledDiscoveryChain)
	mg.WatchedDiscoveryChains = make(map[structs.ServiceName]context.CancelFunc)
	mg.WatchedPeeringServices = make(map[string]map[structs.ServiceName]context.CancelFunc)
	mg.WatchedPeers = make(map[string]context.CancelFunc)
	mg.PeeringServices = make(map[string]map[structs.ServiceName]PeeringServiceValue)
}

// watchMeshBasics watches the CA roots, the trust bundles of the peers, the
// services and the service-resolvers.
func (s *handlerMeshGateway) watchMeshBasics(ctx context.Context) error {
	err := s.dataSources.CARoots.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:   s.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: s.token},
		Source:       *s.source,
	}, rootsWatchID, s.ch)
	if err != nil {
		return err
	}

	// Watch all the trust bundles of the peers that the gateway can need.
	err = s.dataSources.TrustBundleList.Notify(ctx, &cachetype.TrustBundleListRequest{
		Request: &pbpeering.TrustBundleListByServiceRequest{
			Kind:        string(structs.ServiceKindMeshGateway),
			ServiceName: s.service,
			Namespace:   s.proxyID.NamespaceOrDefault(),
			Partition:   s.proxyID.PartitionOrDefault(),
		},
		QueryOptions: structs.QueryOptions{Token: s.token},
	}, peeringTrustBundlesWatchID, s.ch)
	if err != nil {
		return err
	}

	wildcardEntMeta := s.proxyID.WithWildcardNamespace()

	// Watch all the services. The watches of the connect instances of each
	// service start later, after the service list arrives.
	err = s.dataSources.ServiceList.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		Source:         *s.source,
		EnterpriseMeta: *wildcardEntMeta,
	}, serviceListWatchID, s.ch)
	if err != nil {
		return err
	}

	// Watch the service-resolvers to set up the clusters of the service
	// subsets.
	err = s.dataSources.ConfigEntryList.Notify(ctx, &structs.ConfigEntryQuery{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		Kind:           structs.ServiceResolver,
		EnterpriseMeta: *wildcardEntMeta,
	}, serviceResolversWatchID, s.ch)
	if err != nil {
		logging.Named(s.logger, logging.MeshGateway).
			Error("failed to register watch for service-resolver config entries", "error", err)
		return err
	}
	return nil
}

// watchMeshConfigs watches the mesh config entry and the services that the
// partition of this gateway exports to its peers.
func (s *handlerMeshGateway) watchMeshConfigs(ctx context.Context) error {
	err := s.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.MeshConfig,
		Name:           structs.MeshConfigMesh,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(s.proxyID.PartitionOrDefault()),
	}, meshConfigEntryID, s.ch)
	if err != nil {
		return err
	}

	return s.dataSources.ExportedPeeredServices.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		Source:         *s.source,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, exportedServiceListWatchID, s.ch)
}

func (s *handlerMeshGateway) initializeCrossDCWatches(ctx context.Context, snap *ConfigSnapshot) error {
	if s.meta[structs.MetaWANFederationKey] == "1" {
		// This service meta attribute starts the process here, in one place.
		// So the rest of the package does not need this condition.
		err := s.dataSources.FederationStateListMeshGateways.Notify(ctx, &structs.DCSpecificRequest{
			Datacenter:   s.source.Datacenter,
			QueryOptions: structs.QueryOptions{Token: s.token},
			Source:       *s.source,
		}, federationStateListGatewaysWatchID, s.ch)
		if err != nil {
			return err
		}

		err = s.dataSources.Health.Notify(ctx, &structs.ServiceSpecificRequest{
			Datacenter:   s.source.Datacenter,
			QueryOptions: structs.QueryOptions{Token: s.token},
			ServiceName:  structs.ConsulServiceName,
		}, consulServerListWatchID, s.ch)
		if err != nil {
			return err
		}
		snap.MeshGateway.WatchedLocalServers.InitWatch(structs.ConsulServiceName, nil)
	}

	err := s.dataSources.Datacenters.Notify(ctx, &structs.DatacentersRequest{
		QueryOptions: structs.QueryOptions{Token: s.token, MaxAge: 30 * time.Second},
	}, datacentersWatchID, s.ch)
	if err != nil {
		return err
	}

	// After the first update of the datacenters, the handler starts the
	// watches of the gateways in the other datacenters. It cannot do that
	// here, because the datacenters are not known yet.

	return nil
}

func (s *handlerMeshGateway) handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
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
		return nil
	case federationStateListGatewaysWatchID:
		return s.setFedStateGateways(u, snap)
	case serviceListWatchID:
		return s.handleServiceList(ctx, u, snap)
	case datacentersWatchID:
		return s.handleDatacenters(ctx, u, snap)
	case serviceResolversWatchID:
		return setMeshServiceResolvers(u, snap)
	case consulServerListWatchID:
		return setLocalServers(u, snap)
	case exportedServiceListWatchID:
		return s.handleExportedServices(ctx, u, snap)
	case leafWatchID:
		leaf, ok := u.Result.(*structs.IssuedCert)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		// Without exports, the update is stale, so ignore it.
		if len(snap.MeshGateway.ExportedServicesSlice) > 0 {
			snap.MeshGateway.Leaf = leaf
		}
		return nil
	case peeringTrustBundlesWatchID:
		return s.handlePeeringTrustBundles(ctx, u, snap)
	case meshConfigEntryID:
		return s.handleMeshConfig(ctx, u, snap)
	case peerServersWatchID:
		return s.setPeerServers(u, snap)
	default:
		return s.handleUpdateByPrefix(ctx, u, snap)
	}
}

// handleUpdateByPrefix handles the updates of the watches that have a
// prefix in their `CorrelationID`.
func (s *handlerMeshGateway) handleUpdateByPrefix(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	switch {
	case strings.HasPrefix(u.CorrelationID, peeringServiceListWatchID):
		return s.handlePeeringServiceList(ctx, u, snap)
	case strings.HasPrefix(u.CorrelationID, "connect-service:"):
		resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		sn := structs.ServiceNameFromString(strings.TrimPrefix(u.CorrelationID, "connect-service:"))
		if len(resp.Nodes) > 0 {
			snap.MeshGateway.ServiceGroups[sn] = resp.Nodes
		} else {
			delete(snap.MeshGateway.ServiceGroups, sn)
		}
		return nil
	case strings.HasPrefix(u.CorrelationID, "peering-connect-service:"):
		return s.setPeeringServiceNodes(u, snap)
	case strings.HasPrefix(u.CorrelationID, "mesh-gateway:"):
		return s.setGatewayGroup(u, snap)
	case strings.HasPrefix(u.CorrelationID, "discovery-chain:"):
		resp, ok := u.Result.(*structs.DiscoveryChainResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		svc := structs.ServiceNameFromString(strings.TrimPrefix(u.CorrelationID, "discovery-chain:"))
		if !snap.MeshGateway.IsServiceExported(svc) {
			delete(snap.MeshGateway.DiscoveryChain, svc)
			logging.Trace(ctx, s.logger, "discovery-chain watch fired for unknown service", "service", svc)
			return nil
		}
		snap.MeshGateway.DiscoveryChain[svc] = resp.Chain
		return nil
	default:
		return s.handleEntUpdate(logging.Named(s.logger, logging.MeshGateway), ctx, u, snap)
	}
}

// setFedStateGateways stores the mesh gateways of the federation states, and
// the gateways that have a hostname as their address.
func (s *handlerMeshGateway) setFedStateGateways(u UpdateEvent, snap *ConfigSnapshot) error {
	dcIndexedNodes, ok := u.Result.(*structs.DatacenterIndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	mg := &snap.MeshGateway
	mg.FedStateGateways = dcIndexedNodes.DatacenterNodes

	for dc, nodes := range dcIndexedNodes.DatacenterNodes {
		mg.HostnameDatacenters[dc] = hostnameEndpoints(logging.Named(s.logger, logging.MeshGateway), snap.Locality, nodes)
	}
	for dc := range mg.HostnameDatacenters {
		if _, ok := dcIndexedNodes.DatacenterNodes[dc]; !ok {
			delete(mg.HostnameDatacenters, dc)
		}
	}
	return nil
}

// handleServiceList starts a watch of the connect instances of each service,
// and stops the watches of the services that are gone.
func (s *handlerMeshGateway) handleServiceList(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	services, ok := u.Result.(*structs.IndexedServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	mg := &snap.MeshGateway
	meshLogger := logging.Named(s.logger, logging.MeshGateway)
	svcMap := make(map[structs.ServiceName]struct{})
	for _, svc := range services.Services {
		// Add each service to this map. The cleanup below uses it.
		svcMap[svc] = struct{}{}
		if _, ok := mg.WatchedServices[svc]; ok {
			continue
		}

		watchCtx, cancel := context.WithCancel(ctx)
		err := s.dataSources.Health.Notify(watchCtx, &structs.ServiceSpecificRequest{
			Datacenter:     s.source.Datacenter,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			ServiceName:    svc.Name,
			Connect:        true,
			EnterpriseMeta: svc.EnterpriseMeta,
		}, "connect-service:"+svc.String(), s.ch)
		if err != nil {
			meshLogger.Error("failed to register watch for connect-service",
				"service", svc.String(),
				"error", err,
			)
			cancel()
			return err
		}
		mg.WatchedServices[svc] = cancel
	}

	for sid, cancelFn := range mg.WatchedServices {
		if _, ok := svcMap[sid]; ok {
			continue
		}
		meshLogger.Debug("canceling watch for service", "service", sid.String())
		delete(mg.WatchedServices, sid)
		cancelFn()
		// Always remove the service from ServiceGroups when its watch stops.
		delete(mg.ServiceGroups, sid)
	}
	mg.WatchedServicesSet = true
	return nil
}

// handleDatacenters starts a watch of the mesh gateways of each other
// datacenter, and stops the watches of the datacenters that are gone.
func (s *handlerMeshGateway) handleDatacenters(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	datacentersRaw, ok := u.Result.(*[]string)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	if datacentersRaw == nil {
		return errors.New("invalid response with a nil datacenter list")
	}
	datacenters := *datacentersRaw

	for _, dc := range datacenters {
		if dc == s.source.Datacenter {
			continue
		}
		if err := s.watchDatacenterGateways(ctx, snap, dc); err != nil {
			return err
		}
	}

	for key, cancelFn := range snap.MeshGateway.WatchedGateways {
		gk := gatewayKeyFromString(key)
		// The datacenters watch manages only the cross-DC watches.
		if gk.Datacenter == s.source.Datacenter || slices.Contains(datacenters, gk.Datacenter) {
			continue
		}
		delete(snap.MeshGateway.WatchedGateways, key)
		cancelFn()
	}
	return nil
}

// watchDatacenterGateways starts the watch of the mesh gateways of the
// datacenter dc, if it has no watch yet.
func (s *handlerMeshGateway) watchDatacenterGateways(ctx context.Context, snap *ConfigSnapshot, dc string) error {
	entMeta := structs.DefaultEnterpriseMetaInDefaultPartition()
	gk := GatewayKey{Datacenter: dc, Partition: entMeta.PartitionOrDefault()}
	if _, ok := snap.MeshGateway.WatchedGateways[gk.String()]; ok {
		return nil
	}

	watchCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.InternalServiceDump.Notify(watchCtx, &structs.ServiceDumpRequest{
		Datacenter:     dc,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		ServiceKind:    structs.ServiceKindMeshGateway,
		UseServiceKind: true,
		Source:         *s.source,
		EnterpriseMeta: *entMeta,
	}, "mesh-gateway:"+gk.String(), s.ch)
	if err != nil {
		logging.Named(s.logger, logging.MeshGateway).Error("failed to register watch for mesh-gateway",
			"datacenter", dc,
			"partition", entMeta.PartitionOrDefault(),
			"error", err,
		)
		cancel()
		return err
	}
	snap.MeshGateway.WatchedGateways[gk.String()] = cancel
	return nil
}

// setMeshServiceResolvers stores the service-resolvers by service name.
func setMeshServiceResolvers(u UpdateEvent, snap *ConfigSnapshot) error {
	configEntries, ok := u.Result.(*structs.IndexedConfigEntries)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	resolvers := make(map[structs.ServiceName]*structs.ServiceResolverConfigEntry)
	for _, entry := range configEntries.Entries {
		if resolver, ok := entry.(*structs.ServiceResolverConfigEntry); ok {
			resolvers[structs.NewServiceName(resolver.Name, &resolver.EnterpriseMeta)] = resolver
		}
	}
	snap.MeshGateway.ServiceResolvers = resolvers
	return nil
}

// setLocalServers stores the Consul servers of the local datacenter.
func setLocalServers(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	for _, csn := range resp.Nodes {
		if csn.Service.Service != structs.ConsulServiceName {
			return fmt.Errorf("expected service name %q but got %q",
				structs.ConsulServiceName, csn.Service.Service)
		}
		if csn.Node.Datacenter != snap.Datacenter {
			return fmt.Errorf("expected datacenter %q but got %q",
				snap.Datacenter, csn.Node.Datacenter)
		}
	}
	snap.MeshGateway.WatchedLocalServers.Set(structs.ConsulServiceName, resp.Nodes)
	return nil
}

// handleExportedServices stores the services that the gateway exports to
// its peers. It starts or stops the leaf watch, and watches the discovery
// chain of each exported service, as an ingress gateway does.
func (s *handlerMeshGateway) handleExportedServices(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	exportedServices, ok := u.Result.(*structs.IndexedExportedServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	seenServices := make(map[structs.ServiceName][]string) // svc -> peer names
	for peerName, services := range exportedServices.Services {
		for _, svc := range services {
			seenServices[svc] = append(seenServices[svc], peerName)
		}
	}
	// Sort the peer names, so that the xDS output is stable.
	for svc := range seenServices {
		sort.Strings(seenServices[svc])
	}
	peeredServiceList := maps.SliceOfKeys(seenServices)
	structs.ServiceList(peeredServiceList).Sort()

	mg := &snap.MeshGateway
	mg.ExportedServicesSlice = peeredServiceList
	mg.ExportedServicesWithPeers = seenServices
	mg.ExportedServicesSet = true

	if err := s.updateMeshLeafWatch(ctx, mg); err != nil {
		return err
	}
	if err := s.watchExportedChains(ctx, mg); err != nil {
		return err
	}

	// Remove the data of the services that are not in the update.
	for svc, cancelFn := range mg.WatchedDiscoveryChains {
		if _, ok := seenServices[svc]; !ok {
			cancelFn()
			delete(mg.WatchedDiscoveryChains, svc)
		}
	}
	// Clean the DiscoveryChain entries apart from WatchedDiscoveryChains. A
	// canceled discovery watch can fire after the cancel. Then its update
	// event fills the DiscoveryChain entry again, and no known watch cleans
	// it up.
	for svc := range mg.DiscoveryChain {
		if _, ok := seenServices[svc]; !ok {
			delete(mg.DiscoveryChain, svc)
		}
	}
	return nil
}

// updateMeshLeafWatch starts the leaf watch when the gateway has exports, and
// stops it when the gateway has none.
func (s *handlerMeshGateway) updateMeshLeafWatch(ctx context.Context, mg *configSnapshotMeshGateway) error {
	hasExports := len(mg.ExportedServicesSlice) > 0
	switch {
	case hasExports && mg.LeafCertWatchCancel == nil:
		leafCtx, cancel := context.WithCancel(ctx)
		err := s.dataSources.LeafCertificate.Notify(leafCtx, &leafcert.ConnectCALeafRequest{
			Datacenter:     s.source.Datacenter,
			Token:          s.token,
			Kind:           structs.ServiceKindMeshGateway,
			EnterpriseMeta: s.proxyID.EnterpriseMeta,
		}, leafWatchID, s.ch)
		if err != nil {
			cancel()
			return err
		}
		mg.LeafCertWatchCancel = cancel
	case !hasExports && mg.LeafCertWatchCancel != nil:
		mg.LeafCertWatchCancel()
		mg.LeafCertWatchCancel = nil
		mg.Leaf = nil
	}
	return nil
}

// watchExportedChains watches the discovery chain of each exported service
// that has no watch yet.
func (s *handlerMeshGateway) watchExportedChains(ctx context.Context, mg *configSnapshotMeshGateway) error {
	for _, svc := range mg.ExportedServicesSlice {
		if _, ok := mg.WatchedDiscoveryChains[svc]; ok {
			continue
		}

		chainCtx, cancel := context.WithCancel(ctx)
		err := s.dataSources.CompiledDiscoveryChain.Notify(chainCtx, &structs.DiscoveryChainRequest{
			Datacenter:           s.source.Datacenter,
			QueryOptions:         structs.QueryOptions{Token: s.token},
			Name:                 svc.Name,
			EvaluateInDatacenter: s.source.Datacenter,
			EvaluateInNamespace:  svc.NamespaceOrDefault(),
			EvaluateInPartition:  svc.PartitionOrDefault(),
		}, "discovery-chain:"+svc.String(), s.ch)
		if err != nil {
			logging.Named(s.logger, logging.MeshGateway).Error("failed to register watch for discovery chain",
				"service", svc.String(),
				"error", err,
			)
			cancel()
			return err
		}
		mg.WatchedDiscoveryChains[svc] = cancel
	}
	return nil
}

// handlePeeringTrustBundles stores the trust bundles of the peers. For each
// peer, it watches the imported services for the local mesh gateway mode,
// and it stops the watches of the peers that are gone.
func (s *handlerMeshGateway) handlePeeringTrustBundles(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*pbpeering.TrustBundleListByServiceResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	mg := &snap.MeshGateway
	if len(resp.Bundles) > 0 {
		mg.PeeringTrustBundles = resp.Bundles
	}
	mg.PeeringTrustBundlesSet = true

	peers := make(map[string]struct{}, len(resp.Bundles))
	for _, tb := range resp.Bundles {
		peers[tb.PeerName] = struct{}{}
		if err := s.watchPeerServiceList(ctx, mg, tb.PeerName); err != nil {
			return err
		}
	}

	for peerName, cancelFn := range mg.WatchedPeers {
		if _, ok := peers[peerName]; ok {
			continue
		}
		delete(mg.PeeringServices, peerName)
		delete(mg.WatchedPeers, peerName)
		delete(mg.WatchedPeeringServices, peerName)
		cancelFn()
	}
	return nil
}

// watchPeerServiceList starts the watch of the services that the gateway
// imports from the peer peerName, if the peer has no watch yet.
func (s *handlerMeshGateway) watchPeerServiceList(ctx context.Context, mg *configSnapshotMeshGateway, peerName string) error {
	if _, ok := mg.WatchedPeers[peerName]; ok {
		return nil
	}

	watchCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.ServiceList.Notify(watchCtx, &structs.DCSpecificRequest{
		PeerName:       peerName,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		Source:         *s.source,
		EnterpriseMeta: *s.proxyID.WithWildcardNamespace(),
	}, peeringServiceListWatchID+peerName, s.ch)
	if err != nil {
		logging.Named(s.logger, logging.MeshGateway).Error("failed to register watch for mesh-gateway",
			"peer", peerName,
			"partition", structs.DefaultEnterpriseMetaInDefaultPartition().PartitionOrDefault(),
			"error", err,
		)
		cancel()
		return err
	}
	mg.WatchedPeers[peerName] = cancel
	return nil
}

// handleMeshConfig stores the mesh config entry. When the entry lets the
// peers connect through the mesh gateways, it watches the peer servers and
// the local servers. Else it stops those watches.
func (s *handlerMeshGateway) handleMeshConfig(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	meshConf, ok := resp.Entry.(*structs.MeshConfigEntry)
	if resp.Entry != nil && !ok {
		return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
	}
	mg := &snap.MeshGateway
	mg.MeshConfig = meshConf
	mg.MeshConfigSet = true

	wanFederation := s.meta[structs.MetaWANFederationKey] == "1"
	if !meshConf.PeerThroughMeshGateways() {
		// An operator deleted the entry, or its flag is off. Stop the watches
		// that the flag started before. WAN federation always needs the watch of the
		// local servers, so keep it then.
		if !wanFederation {
			mg.WatchedLocalServers.CancelWatch(structs.ConsulServiceName)
		}
		if mg.PeerServersWatchCancel != nil {
			mg.PeerServersWatchCancel()
			mg.PeerServersWatchCancel = nil
			mg.PeerServers = nil
		}
		return nil
	}

	if err := s.watchPeerServers(ctx, snap); err != nil {
		return err
	}
	// WAN federation starts the watch of the local servers itself.
	if wanFederation || mg.WatchedLocalServers.IsWatched(structs.ConsulServiceName) {
		return nil
	}

	notifyCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.Health.Notify(notifyCtx, &structs.ServiceSpecificRequest{
		Datacenter:   s.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: s.token},
		ServiceName:  structs.ConsulServiceName,
	}, consulServerListWatchID, s.ch)
	if err != nil {
		cancel()
		return fmt.Errorf("failed to watch local consul servers: %w", err)
	}
	mg.WatchedLocalServers.InitWatch(structs.ConsulServiceName, cancel)
	return nil
}

// watchPeerServers watches the peerings of all the partitions, to set up the
// outbound routes of the control plane. The Consul servers are in the
// default partition, so only a gateway there does this.
func (s *handlerMeshGateway) watchPeerServers(ctx context.Context, snap *ConfigSnapshot) error {
	if !snap.ProxyID.InDefaultPartition() || snap.MeshGateway.PeerServersWatchCancel != nil {
		return nil
	}

	peeringListCtx, cancel := context.WithCancel(ctx)
	err := s.dataSources.PeeringList.Notify(peeringListCtx, &cachetype.PeeringListRequest{
		Request: &pbpeering.PeeringListRequest{
			Partition: acl.WildcardPartitionName,
		},
		QueryOptions: structs.QueryOptions{Token: s.token},
	}, peerServersWatchID, s.ch)
	if err != nil {
		logging.Named(s.logger, logging.MeshGateway).Error("failed to register watch for peering list", "error", err)
		cancel()
		return err
	}
	snap.MeshGateway.PeerServersWatchCancel = cancel
	return nil
}

// setPeerServers stores the server addresses of each peering that this
// cluster dials.
func (s *handlerMeshGateway) setPeerServers(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*pbpeering.PeeringListResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	meshLogger := logging.Named(s.logger, logging.MeshGateway)
	peerServers := make(map[string]PeerServersValue)
	for _, peering := range resp.Peerings {
		// Keep only the outbound connections. A check of the peering status
		// needs the leader, which holds the peer streams. This code allows
		// stale reads, so some peerings can be in a delete or end state.
		if !peering.ShouldDial() {
			continue
		}

		// More than one peering can use the same Consul servers, because a
		// datacenter can have more than one partition. Use the addresses of
		// the peering with the latest Raft index.
		if existing, ok := peerServers[peering.PeerServerName]; ok && existing.Index >= peering.ModifyIndex {
			continue
		}

		hostnames, ips := peerHostnamesAndIPs(meshLogger, peering.Name, peering.GetAddressesToDial())
		switch {
		case len(hostnames) > 0:
			peerServers[peering.PeerServerName] = PeerServersValue{
				Addresses: hostnames,
				Index:     peering.ModifyIndex,
				UseCDS:    true,
			}
		case len(ips) > 0:
			peerServers[peering.PeerServerName] = PeerServersValue{
				Addresses: ips,
				Index:     peering.ModifyIndex,
			}
		}
	}
	snap.MeshGateway.PeerServers = peerServers
	return nil
}

// handlePeeringServiceList starts a watch of the connect instances of each
// service that the gateway imports from a peer. It stops the watches of the
// services that are gone.
func (s *handlerMeshGateway) handlePeeringServiceList(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	services, ok := u.Result.(*structs.IndexedServiceList)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	mg := &snap.MeshGateway
	meshLogger := logging.Named(s.logger, logging.MeshGateway)
	peerName := strings.TrimPrefix(u.CorrelationID, peeringServiceListWatchID)
	if _, ok := mg.WatchedPeeringServices[peerName]; !ok {
		mg.WatchedPeeringServices[peerName] = make(map[structs.ServiceName]context.CancelFunc)
	}
	watched := mg.WatchedPeeringServices[peerName]

	svcMap := make(map[structs.ServiceName]struct{})
	for _, svc := range services.Services {
		// Add each service to this map. The cleanup below uses it.
		svcMap[svc] = struct{}{}
		if _, ok := watched[svc]; ok {
			continue
		}

		watchCtx, cancel := context.WithCancel(ctx)
		err := s.dataSources.Health.Notify(watchCtx, &structs.ServiceSpecificRequest{
			PeerName:       peerName,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			ServiceName:    svc.Name,
			Connect:        true,
			EnterpriseMeta: svc.EnterpriseMeta,
		}, "peering-connect-service:"+peerName+":"+svc.String(), s.ch)
		if err != nil {
			meshLogger.Error("failed to register watch for connect-service",
				"service", svc.String(),
				"error", err,
			)
			cancel()
			return err
		}
		watched[svc] = cancel
	}

	for sn, cancelFn := range watched {
		if _, ok := svcMap[sn]; ok {
			continue
		}
		meshLogger.Debug("canceling watch for service", "service", sn.String())
		delete(watched, sn)
		delete(mg.PeeringServices[peerName], sn)
		cancelFn()
	}
	return nil
}

// setPeeringServiceNodes stores the instances of a service that the gateway
// imports from a peer. Instances with a hostname address use CDS.
func (s *handlerMeshGateway) setPeeringServiceNodes(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	key := strings.TrimPrefix(u.CorrelationID, "peering-connect-service:")
	peer, snString, ok := strings.Cut(key, ":")
	if !ok {
		return nil
	}
	sn := structs.ServiceNameFromString(snString)
	mg := &snap.MeshGateway

	if len(resp.Nodes) == 0 {
		delete(mg.PeeringServices[peer], sn)
		return nil
	}
	if _, ok := mg.PeeringServices[peer]; !ok {
		mg.PeeringServices[peer] = make(map[structs.ServiceName]PeeringServiceValue)
	}
	if eps := hostnameEndpoints(s.logger, GatewayKey{}, resp.Nodes); len(eps) > 0 {
		mg.PeeringServices[peer][sn] = PeeringServiceValue{Nodes: eps, UseCDS: true}
		return nil
	}
	mg.PeeringServices[peer][sn] = PeeringServiceValue{Nodes: resp.Nodes}
	return nil
}

// setGatewayGroup stores the mesh gateways of a datacenter, and the gateways
// that have a hostname as their address.
func (s *handlerMeshGateway) setGatewayGroup(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	mg := &snap.MeshGateway
	key := strings.TrimPrefix(u.CorrelationID, "mesh-gateway:")
	delete(mg.GatewayGroups, key)
	delete(mg.HostnameDatacenters, key)
	if len(resp.Nodes) > 0 {
		mg.GatewayGroups[key] = resp.Nodes
		mg.HostnameDatacenters[key] = hostnameEndpoints(logging.Named(s.logger, logging.MeshGateway), snap.Locality, resp.Nodes)
	}
	return nil
}

// peerHostnamesAndIPs returns the hostname addresses and the IP addresses of
// a peer, in sorted order. It skips each address that does not parse. It
// sorts a copy, because the slice of the caller is a field of the peering
// that other readers share.
func peerHostnamesAndIPs(logger *slog.Logger, peerName string, addresses []string) (hostnames, ips []structs.ServiceAddress) {
	sorted := slices.Clone(addresses)
	slices.Sort(sorted)

	for _, addr := range sorted {
		host, rawPort, splitErr := net.SplitHostPort(addr)
		port, convErr := strconv.Atoi(rawPort)
		if splitErr != nil || convErr != nil {
			logger.Warn("unable to parse ip and port from peer server address. skipping address.",
				"peer", peerName, "address", addr)
			continue
		}

		sa := structs.ServiceAddress{Address: host, Port: port}
		if net.ParseIP(host) != nil {
			ips = append(ips, sa)
		} else {
			hostnames = append(hostnames, sa)
		}
	}

	if len(hostnames) > 0 && len(ips) > 0 {
		logger.Warn("peer server address list contains mix of hostnames and IP addresses; only hostnames will be passed to Envoy",
			"peer", peerName)
	}
	return hostnames, ips
}
