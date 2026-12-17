// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	cachetype "github.com/infrashift/openmiso/agent/cache-types"
	"github.com/infrashift/openmiso/agent/leafcert"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

type handlerTerminatingGateway struct {
	handlerState
}

// initialize sets up the initial watches needed based on the terminating-gateway registration
func (s *handlerTerminatingGateway) initialize(ctx context.Context) (ConfigSnapshot, error) {
	snap := newConfigSnapshotFromServiceInstance(&s.serviceInstance, &s.stateConfig)
	// Watch for root changes
	err := s.dataSources.CARoots.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:   s.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: s.token},
		Source:       *s.source,
	}, rootsWatchID, s.ch)
	if err != nil {
		s.logger.Error("failed to register watch for root changes", "error", err)
		return snap, err
	}

	// Get information about the entire service mesh.
	err = s.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.MeshConfig,
		Name:           structs.MeshConfigMesh,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(s.proxyID.PartitionOrDefault()),
	}, meshConfigEntryID, s.ch)
	if err != nil {
		return snap, err
	}

	// Watch for the terminating-gateway's linked services
	err = s.dataSources.GatewayServices.Notify(ctx, &structs.ServiceSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		ServiceName:    s.service,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, gatewayServicesWatchID, s.ch)
	if err != nil {
		s.logger.Error("failed to register watch for linked services", "error", err)
		return snap, err
	}

	snap.TerminatingGateway.WatchedServices = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.WatchedIntentions = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.Intentions = make(map[structs.ServiceName]structs.SimplifiedIntentions)
	snap.TerminatingGateway.WatchedLeaves = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.ServiceLeaves = make(map[structs.ServiceName]*structs.IssuedCert)
	snap.TerminatingGateway.WatchedConfigs = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.ServiceConfigs = make(map[structs.ServiceName]*structs.ServiceConfigResponse)
	snap.TerminatingGateway.WatchedResolvers = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.ServiceResolvers = make(map[structs.ServiceName]*structs.ServiceResolverConfigEntry)
	snap.TerminatingGateway.ServiceResolversSet = make(map[structs.ServiceName]bool)
	snap.TerminatingGateway.ServiceGroups = make(map[structs.ServiceName]structs.CheckServiceNodes)
	snap.TerminatingGateway.GatewayServices = make(map[structs.ServiceName]structs.GatewayService)
	snap.TerminatingGateway.DestinationServices = make(map[structs.ServiceName]structs.GatewayService)
	snap.TerminatingGateway.HostnameServices = make(map[structs.ServiceName]structs.CheckServiceNodes)
	snap.TerminatingGateway.WatchedInboundPeerTrustBundles = make(map[structs.ServiceName]context.CancelFunc)
	snap.TerminatingGateway.InboundPeerTrustBundles = make(map[structs.ServiceName][]*pbpeering.PeeringTrustBundle)
	return snap, nil
}

func (s *handlerTerminatingGateway) handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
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
	case meshConfigEntryID:
		return setTerminatingMeshConfig(u, &snap.TerminatingGateway)
	case gatewayServicesWatchID:
		// Update the watches from the current list of the services of the
		// terminating gateway.
		return s.handleGatewayServices(ctx, u, snap)
	default:
		return s.handleServiceUpdate(u, snap)
	}
}

// setTerminatingMeshConfig stores the mesh config entry. An empty response
// clears it.
func setTerminatingMeshConfig(u UpdateEvent, tg *configSnapshotTerminatingGateway) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	tg.MeshConfig = nil
	if resp.Entry != nil {
		meshConf, ok := resp.Entry.(*structs.MeshConfigEntry)
		if !ok {
			return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
		}
		tg.MeshConfig = meshConf
	}
	tg.MeshConfigSet = true
	return nil
}

// handleServiceUpdate stores the data of a watch of one linked service.
func (s *handlerTerminatingGateway) handleServiceUpdate(u UpdateEvent, snap *ConfigSnapshot) error {
	tg := &snap.TerminatingGateway
	switch {
	case strings.HasPrefix(u.CorrelationID, externalServiceIDPrefix):
		return s.setExternalServiceNodes(u, snap)
	case strings.HasPrefix(u.CorrelationID, serviceLeafIDPrefix):
		// Store the leaf cert of a watched service.
		leaf, ok := u.Result.(*structs.IssuedCert)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		tg.ServiceLeaves[serviceNameFromID(u.CorrelationID, serviceLeafIDPrefix)] = leaf
	case strings.HasPrefix(u.CorrelationID, serviceConfigIDPrefix):
		serviceConfig, ok := u.Result.(*structs.ServiceConfigResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		tg.ServiceConfigs[serviceNameFromID(u.CorrelationID, serviceConfigIDPrefix)] = serviceConfig
	case strings.HasPrefix(u.CorrelationID, serviceResolverIDPrefix):
		return setServiceResolver(u, tg)
	case strings.HasPrefix(u.CorrelationID, serviceIntentionsIDPrefix):
		resp, ok := u.Result.(structs.SimplifiedIntentions)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		tg.Intentions[serviceNameFromID(u.CorrelationID, serviceIntentionsIDPrefix)] = resp
	case strings.HasPrefix(u.CorrelationID, peerTrustBundleIDPrefix):
		resp, ok := u.Result.(*pbpeering.TrustBundleListByServiceResponse)
		if !ok {
			return fmt.Errorf("invalid type for response: %T", u.Result)
		}
		// The same rule as for a connect proxy: an empty list removes the old
		// bundles of the service.
		sn := serviceNameFromID(u.CorrelationID, peerTrustBundleIDPrefix)
		if len(resp.Bundles) == 0 {
			delete(tg.InboundPeerTrustBundles, sn)
		} else {
			tg.InboundPeerTrustBundles[sn] = resp.Bundles
		}
	default:
		// Ignore the other watches.
	}
	return nil
}

// serviceNameFromID returns the service name in a `CorrelationID` after its
// prefix.
func serviceNameFromID(correlationID, prefix string) structs.ServiceName {
	return structs.ServiceNameFromString(strings.TrimPrefix(correlationID, prefix))
}

// setExternalServiceNodes stores the instances of a linked service, and the
// instances that have a hostname as their address.
func (s *handlerTerminatingGateway) setExternalServiceNodes(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.IndexedCheckServiceNodes)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	tg := &snap.TerminatingGateway
	sn := serviceNameFromID(u.CorrelationID, externalServiceIDPrefix)
	delete(tg.ServiceGroups, sn)
	delete(tg.HostnameServices, sn)

	if len(resp.Nodes) > 0 {
		tg.ServiceGroups[sn] = resp.Nodes
		tg.HostnameServices[sn] = hostnameEndpoints(s.logger, snap.Locality, resp.Nodes)
	}
	return nil
}

// setServiceResolver stores the service-resolver of a linked service. A
// deleted resolver gives a nil entry, and then this clears the resolver.
func setServiceResolver(u UpdateEvent, tg *configSnapshotTerminatingGateway) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	sn := serviceNameFromID(u.CorrelationID, serviceResolverIDPrefix)
	// A namespace has at most one service-resolver for a service.
	if resolver, ok := resp.Entry.(*structs.ServiceResolverConfigEntry); ok {
		tg.ServiceResolvers[sn] = resolver
		tg.ServiceResolversSet[sn] = true
		return nil
	}
	delete(tg.ServiceResolvers, sn)
	tg.ServiceResolversSet[sn] = false
	return nil
}

// handleGatewayServices starts the watches of each linked service of the
// gateway, and stops the watches of the services that are gone.
func (s *handlerTerminatingGateway) handleGatewayServices(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	services, ok := u.Result.(*structs.IndexedGatewayServices)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	tg := &snap.TerminatingGateway
	svcMap := make(map[structs.ServiceName]struct{})
	for _, svc := range services.Services {
		// Add each service to this map. The cleanup below uses it.
		svcMap[svc.Service] = struct{}{}

		// Store the gateway <-> service mapping. The gateway uses it to start
		// TLS to the service.
		if svc.ServiceKind == structs.GatewayServiceKindDestination {
			tg.DestinationServices[svc.Service] = *svc
		} else {
			tg.GatewayServices[svc.Service] = *svc
		}

		if err := s.watchGatewayService(ctx, tg, svc); err != nil {
			return err
		}
	}

	removeOldGatewayServices(s.logger, tg, svcMap)
	return nil
}

// watchGatewayService starts each watch of the linked service svc that does
// not exist yet.
func (s *handlerTerminatingGateway) watchGatewayService(ctx context.Context, tg *configSnapshotTerminatingGateway, svc *structs.GatewayService) error {
	isDestination := svc.ServiceKind == structs.GatewayServiceKindDestination
	if !isDestination {
		if err := s.watchServiceEndpoints(ctx, tg, svc.Service); err != nil {
			return err
		}
	}
	if err := s.watchServicePolicies(ctx, tg, svc.Service); err != nil {
		return err
	}
	if err := s.watchServiceTLS(ctx, tg, svc.Service); err != nil {
		return err
	}
	if isDestination {
		return nil
	}

	// The service-resolvers give the clusters and endpoints of the service
	// subsets.
	return s.startServiceWatch(ctx, tg.WatchedResolvers, svc.Service, "a service-resolver", func(watchCtx context.Context) error {
		return s.dataSources.ConfigEntry.Notify(watchCtx, &structs.ConfigEntryQuery{
			Datacenter:     s.source.Datacenter,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			Kind:           structs.ServiceResolver,
			Name:           svc.Service.Name,
			EnterpriseMeta: svc.Service.EnterpriseMeta,
		}, serviceResolverIDPrefix+svc.Service.String(), s.ch)
	})
}

// watchServiceEndpoints watches the health endpoint to find the instances
// of the service sn.
func (s *handlerTerminatingGateway) watchServiceEndpoints(ctx context.Context, tg *configSnapshotTerminatingGateway, sn structs.ServiceName) error {
	return s.startServiceWatch(ctx, tg.WatchedServices, sn, "external-service", func(watchCtx context.Context) error {
		return s.dataSources.Health.Notify(watchCtx, &structs.ServiceSpecificRequest{
			Datacenter:     s.source.Datacenter,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			ServiceName:    sn.Name,
			EnterpriseMeta: sn.EnterpriseMeta,

			// The gateway is the proxy of the service, so do NOT find other
			// proxies.
			Connect: false,
		}, externalServiceIDPrefix+sn.String(), s.ch)
	})
}

// watchServicePolicies watches the intentions to the service sn, which the
// gateway enforces, and the trust bundles of the peers of sn.
func (s *handlerTerminatingGateway) watchServicePolicies(ctx context.Context, tg *configSnapshotTerminatingGateway, sn structs.ServiceName) error {
	err := s.startServiceWatch(ctx, tg.WatchedIntentions, sn, "service-intentions", func(watchCtx context.Context) error {
		return s.dataSources.Intentions.Notify(watchCtx, &structs.ServiceSpecificRequest{
			Datacenter:     s.source.Datacenter,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			EnterpriseMeta: sn.EnterpriseMeta,
			ServiceName:    sn.Name,
		}, serviceIntentionsIDPrefix+sn.String(), s.ch)
	})
	if err != nil {
		return err
	}

	return s.startServiceWatch(ctx, tg.WatchedInboundPeerTrustBundles, sn, "peer trust bundles", func(watchCtx context.Context) error {
		return s.dataSources.TrustBundleList.Notify(watchCtx, &cachetype.TrustBundleListRequest{
			Request: &pbpeering.TrustBundleListByServiceRequest{
				ServiceName: sn.Name,
				Namespace:   sn.NamespaceOrDefault(),
				Partition:   sn.PartitionOrDefault(),
			},
			QueryOptions: structs.QueryOptions{Token: s.token},
		}, peerTrustBundleIDPrefix+sn.String(), s.ch)
	})
}

// watchServiceTLS watches the leaf certificate and the resolved service
// config of the service sn. The leaf ends the mTLS connections for the
// service. The config gives the protocol of the service.
func (s *handlerTerminatingGateway) watchServiceTLS(ctx context.Context, tg *configSnapshotTerminatingGateway, sn structs.ServiceName) error {
	err := s.startServiceWatch(ctx, tg.WatchedLeaves, sn, "a service-leaf", func(watchCtx context.Context) error {
		return s.dataSources.LeafCertificate.Notify(watchCtx, &leafcert.ConnectCALeafRequest{
			Datacenter:     s.source.Datacenter,
			Token:          s.token,
			Service:        sn.Name,
			EnterpriseMeta: sn.EnterpriseMeta,
		}, serviceLeafIDPrefix+sn.String(), s.ch)
	})
	if err != nil {
		return err
	}

	return s.startServiceWatch(ctx, tg.WatchedConfigs, sn, "a resolved service config", func(watchCtx context.Context) error {
		return s.dataSources.ResolvedServiceConfig.Notify(watchCtx, &structs.ServiceConfigRequest{
			Datacenter:     s.source.Datacenter,
			QueryOptions:   structs.QueryOptions{Token: s.token},
			Name:           sn.Name,
			EnterpriseMeta: sn.EnterpriseMeta,
		}, serviceConfigIDPrefix+sn.String(), s.ch)
	})
}

// startServiceWatch starts a watch of the service sn with the function
// start, if watched has no watch for sn. It stores the cancel function in
// watched.
func (s *handlerTerminatingGateway) startServiceWatch(
	ctx context.Context,
	watched map[structs.ServiceName]context.CancelFunc,
	sn structs.ServiceName,
	what string,
	start func(watchCtx context.Context) error, // semscope: allow(NASA-P10-09) each watch gives its own data source call.
) error {
	if _, ok := watched[sn]; ok {
		return nil
	}

	watchCtx, cancel := context.WithCancel(ctx)
	if err := start(watchCtx); err != nil {
		s.logger.Error("failed to register watch for "+what,
			"service", sn.String(),
			"error", err,
		)
		cancel()
		return err
	}
	watched[sn] = cancel
	return nil
}

// removeOldGatewayServices stops the watches and removes the data of the
// services that are not in keep.
func removeOldGatewayServices(logger *slog.Logger, tg *configSnapshotTerminatingGateway, keep map[structs.ServiceName]struct{}) {
	deleteOldServices(tg.GatewayServices, keep)
	deleteOldServices(tg.DestinationServices, keep)
	deleteOldServices(tg.HostnameServices, keep)

	cancelOldServiceWatches(logger, tg.WatchedServices, keep, "service")
	deleteOldServices(tg.ServiceGroups, keep)

	cancelOldServiceWatches(logger, tg.WatchedLeaves, keep, "leaf cert")
	deleteOldServices(tg.ServiceLeaves, keep)

	cancelOldServiceWatches(logger, tg.WatchedConfigs, keep, "resolved service config")
	deleteOldServices(tg.ServiceConfigs, keep)

	cancelOldServiceWatches(logger, tg.WatchedResolvers, keep, "service-resolver")
	deleteOldServices(tg.ServiceResolvers, keep)
	deleteOldServices(tg.ServiceResolversSet, keep)

	cancelOldServiceWatches(logger, tg.WatchedInboundPeerTrustBundles, keep, "peered trust bundle")
	deleteOldServices(tg.InboundPeerTrustBundles, keep)

	cancelOldServiceWatches(logger, tg.WatchedIntentions, keep, "intention")
	deleteOldServices(tg.Intentions, keep)
}

// deleteOldServices removes each service of m that is not in keep.
func deleteOldServices[V any](m map[structs.ServiceName]V, keep map[structs.ServiceName]struct{}) {
	for sn := range m {
		if _, ok := keep[sn]; !ok {
			delete(m, sn)
		}
	}
}

// cancelOldServiceWatches cancels and removes each watch of watched that is
// not for a service in keep.
func cancelOldServiceWatches(logger *slog.Logger, watched map[structs.ServiceName]context.CancelFunc, keep map[structs.ServiceName]struct{}, what string) {
	for sn, cancelFn := range watched {
		if _, ok := keep[sn]; ok {
			continue
		}
		logger.Debug("canceling watch for "+what, "service", sn.String())
		delete(watched, sn)
		cancelFn()
	}
}
