// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"fmt"
	"maps"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/leafcert"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

var _ kindHandler = (*handlerAPIGateway)(nil) // semscope: allow(NASA-P10-06) a compile-time check of the interface.

// handlerAPIGateway generates a new ConfigSnapshot in response to
// changes related to an api-gateway.
type handlerAPIGateway struct {
	handlerState
}

// initialize sets up the initial watches needed based on the api-gateway registration
func (h *handlerAPIGateway) initialize(ctx context.Context) (ConfigSnapshot, error) {
	snap := newConfigSnapshotFromServiceInstance(&h.serviceInstance, &h.stateConfig)

	// Watch for root changes
	err := h.dataSources.CARoots.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:   h.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: h.token},
		Source:       *h.source,
	}, rootsWatchID, h.ch)
	if err != nil {
		return snap, err
	}

	// Get information about the entire service mesh.
	err = h.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.MeshConfig,
		Name:           structs.MeshConfigMesh,
		Datacenter:     h.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: h.token},
		EnterpriseMeta: *structs.DefaultEnterpriseMetaInPartition(h.proxyID.PartitionOrDefault()),
	}, meshConfigEntryID, h.ch)
	if err != nil {
		return snap, err
	}

	// Watch the api-gateway's config entry
	err = h.subscribeToConfigEntry(ctx, structs.APIGateway, h.service, h.proxyID.EnterpriseMeta, apiGatewayConfigWatchID)
	if err != nil {
		return snap, err
	}

	initAPIGatewayMaps(&snap.APIGateway)
	return snap, nil
}

// initAPIGatewayMaps makes the empty maps of an API gateway snapshot. The
// upstream handler sets some of these maps, but it does not make them.
func initAPIGatewayMaps(ag *configSnapshotAPIGateway) {
	ag.Listeners = make(map[string]structs.APIGatewayListener)
	ag.BoundListeners = make(map[string]structs.BoundAPIGatewayListener)
	ag.HTTPRoutes = watch.NewMap[structs.ResourceReference, *structs.HTTPRouteConfigEntry]()
	ag.TCPRoutes = watch.NewMap[structs.ResourceReference, *structs.TCPRouteConfigEntry]()
	ag.Certificates = watch.NewMap[structs.ResourceReference, *structs.InlineCertificateConfigEntry]()
	ag.FileCertificates = watch.NewMap[structs.ResourceReference, *structs.FileSystemCertificateConfigEntry]()

	ag.Upstreams = make(listenerRouteUpstreams)
	ag.UpstreamsSet = make(routeUpstreamSet)

	ag.DiscoveryChain = make(map[UpstreamID]*structs.CompiledDiscoveryChain)
	ag.PeerUpstreamEndpoints = watch.NewMap[UpstreamID, structs.CheckServiceNodes]()
	ag.PeerUpstreamEndpointsUseHostnames = make(map[UpstreamID]struct{})
	ag.UpstreamPeerTrustBundles = watch.NewMap[string, *pbpeering.PeeringTrustBundle]()
	ag.WatchedDiscoveryChains = make(map[UpstreamID]context.CancelFunc)
	ag.WatchedGateways = make(map[UpstreamID]map[string]context.CancelFunc)
	ag.WatchedGatewayEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	ag.WatchedLocalGWEndpoints = watch.NewMap[string, structs.CheckServiceNodes]()
	ag.WatchedUpstreams = make(map[UpstreamID]map[string]context.CancelFunc)
	ag.WatchedUpstreamEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
}

func (h *handlerAPIGateway) subscribeToConfigEntry(ctx context.Context, kind, name string, entMeta acl.EnterpriseMeta, watchID string) error {
	return h.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           kind,
		Name:           name,
		Datacenter:     h.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: h.token},
		EnterpriseMeta: entMeta,
	}, watchID, h.ch)
}

// handleUpdate responds to changes in the api-gateway. It follows the
// resources that attach to the gateway, and collects the data that xDS
// needs. These resources are the bound-api-gateway, the http-routes, the
// tcp-routes, the inline-certificates and the file-system-certificates.
func (h *handlerAPIGateway) handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	if u.Err != nil {
		return fmt.Errorf("error filling agent cache: %w", u.Err)
	}

	var err error
	switch u.CorrelationID {
	case rootsWatchID:
		err = h.handleRootCAUpdate(u, snap)
	case apiGatewayConfigWatchID, boundGatewayConfigWatchID:
		err = h.handleGatewayConfigUpdate(ctx, u, snap, u.CorrelationID)
	case inlineCertificateConfigWatchID:
		err = h.handleInlineCertConfigUpdate(ctx, u, snap)
	case fileSystemCertificateConfigWatchID:
		err = handleFileCertConfigUpdate(u, snap)
	case routeConfigWatchID:
		err = h.handleRouteConfigUpdate(ctx, u, snap)
	default:
		err = (*handlerUpstreams)(h).handleUpdateUpstreams(ctx, u, snap)
	}
	if err != nil {
		return err
	}
	return h.recompileDiscoveryChains(snap)
}

// handleRootCAUpdate responds to changes in the watched root CA for a gateway
func (h *handlerAPIGateway) handleRootCAUpdate(u UpdateEvent, snap *ConfigSnapshot) error {
	roots, ok := u.Result.(*structs.IndexedCARoots)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	snap.Roots = roots
	return nil
}

// handleGatewayConfigUpdate responds to changes in the watched config
// entries of a gateway. The api-gateway config entry gives the listeners.
// After the first api-gateway config entry, the handler watches the
// bound-api-gateway config entry. That entry gives the routes and the
// certificates that attach to the gateway, and the handler watches them too.
func (h *handlerAPIGateway) handleGatewayConfigUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot, correlationID string) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	if resp.Entry == nil {
		// An empty response tells that the watch is ready, or that an
		// operator deleted the entry. The handler marks the entry as loaded,
		// so that a minimal xDS snapshot can configure the gateway before the
		// entry exists. After a delete, it removes the listeners and the
		// routes, so that the gateway does not serve the deleted
		// configuration.
		return h.clearGatewayConfig(ctx, snap, correlationID)
	}

	switch gwConf := resp.Entry.(type) {
	case *structs.BoundAPIGatewayConfigEntry:
		if err := h.setBoundGatewayConfig(ctx, snap, gwConf); err != nil {
			return err
		}
	case *structs.APIGatewayConfigEntry:
		if err := h.setGatewayConfig(ctx, snap, gwConf); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
	}
	return h.watchIngressLeafCert(ctx, snap)
}

// clearGatewayConfig handles an empty response of a gateway config entry
// watch. Before the first entry, it only marks the entry as loaded. After a
// delete, it puts an entry without listeners in place of the old entry. The
// entry is not nil, because the xDS code reads it.
func (h *handlerAPIGateway) clearGatewayConfig(ctx context.Context, snap *ConfigSnapshot, correlationID string) error {
	ag := &snap.APIGateway
	switch correlationID {
	case apiGatewayConfigWatchID:
		ag.GatewayConfigLoaded = true
		if ag.GatewayConfig != nil {
			ag.GatewayConfig = &structs.APIGatewayConfigEntry{
				Kind:           structs.APIGateway,
				Name:           h.service,
				EnterpriseMeta: h.proxyID.EnterpriseMeta,
			}
			ag.Listeners = make(map[string]structs.APIGatewayListener)
		}
	case boundGatewayConfigWatchID:
		ag.BoundGatewayConfigLoaded = true
		if ag.BoundGatewayConfig != nil {
			return h.setBoundGatewayConfig(ctx, snap, &structs.BoundAPIGatewayConfigEntry{
				Kind:           structs.BoundAPIGateway,
				Name:           h.service,
				EnterpriseMeta: h.proxyID.EnterpriseMeta,
			})
		}
	}
	return nil
}

// setGatewayConfig stores the api-gateway config entry and its listeners.
// The first time, it also watches the bound-api-gateway config entry.
func (h *handlerAPIGateway) setGatewayConfig(ctx context.Context, snap *ConfigSnapshot, gwConf *structs.APIGatewayConfigEntry) error {
	ag := &snap.APIGateway
	ag.GatewayConfig = gwConf
	// Make the map again, so that a removed listener goes out of it.
	ag.Listeners = make(map[string]structs.APIGatewayListener, len(gwConf.Listeners))
	for i := range gwConf.Listeners {
		ag.Listeners[gwConf.Listeners[i].Name] = gwConf.Listeners[i]
	}
	ag.GatewayConfigLoaded = true

	// The name of the bound gateway does not change, so one watch is
	// enough. Before, each update added one more watch.
	if ag.BoundGatewayConfigWatched {
		return nil
	}
	err := h.subscribeToConfigEntry(ctx, structs.BoundAPIGateway, h.service, h.proxyID.EnterpriseMeta, boundGatewayConfigWatchID)
	if err != nil {
		return err
	}
	ag.BoundGatewayConfigWatched = true
	return nil
}

// setBoundGatewayConfig stores the bound-api-gateway config entry. It
// watches the routes and the certificates that attach to each listener, and
// stops the watches of the resources that are gone.
func (h *handlerAPIGateway) setBoundGatewayConfig(ctx context.Context, snap *ConfigSnapshot, gwConf *structs.BoundAPIGatewayConfigEntry) error {
	ag := &snap.APIGateway
	ag.BoundGatewayConfig = gwConf
	// Make the map again, so that a removed listener goes out of it.
	ag.BoundListeners = make(map[string]structs.BoundAPIGatewayListener, len(gwConf.Listeners))

	seenRefs := make(map[structs.ResourceReference]struct{})
	for i := range gwConf.Listeners {
		listener := &gwConf.Listeners[i]
		ag.BoundListeners[listener.Name] = *listener
		if err := h.watchListenerRefs(ctx, ag, listener, seenRefs); err != nil {
			return err
		}
	}

	stopDetachedRefs(ag, seenRefs)
	ag.BoundGatewayConfigLoaded = true
	return nil
}

// watchListenerRefs watches each route and each certificate that
// attaches to the listener. It adds each reference to seenRefs.
func (h *handlerAPIGateway) watchListenerRefs(ctx context.Context, ag *configSnapshotAPIGateway, listener *structs.BoundAPIGatewayListener, seenRefs map[structs.ResourceReference]struct{}) error {
	for _, ref := range listener.Routes {
		seenRefs[ref] = struct{}{}
		watchCtx, cancel := context.WithCancel(ctx)
		switch ref.Kind {
		case structs.HTTPRoute:
			ag.HTTPRoutes.InitWatch(ref, cancel)
		case structs.TCPRoute:
			ag.TCPRoutes.InitWatch(ref, cancel)
		default:
			cancel()
			return fmt.Errorf("unexpected route kind on gateway: %s", ref.Kind)
		}
		if err := h.subscribeToConfigEntry(watchCtx, ref.Kind, ref.Name, ref.EnterpriseMeta, routeConfigWatchID); err != nil {
			return err
		}
	}

	for _, ref := range listener.Certificates {
		seenRefs[ref] = struct{}{}
		watchCtx, cancel := context.WithCancel(ctx)
		watchID := inlineCertificateConfigWatchID
		if ref.Kind == structs.FileSystemCertificate {
			watchID = fileSystemCertificateConfigWatchID
			ag.FileCertificates.InitWatch(ref, cancel)
		} else {
			ag.Certificates.InitWatch(ref, cancel)
		}
		if err := h.subscribeToConfigEntry(watchCtx, ref.Kind, ref.Name, ref.EnterpriseMeta, watchID); err != nil {
			return err
		}
	}
	return nil
}

// stopDetachedRefs stops the watches of the routes and the certificates that
// are not in seenRefs. It removes the upstreams of those routes. Then it
// stops the upstream watches that no route uses.
func stopDetachedRefs(ag *configSnapshotAPIGateway, seenRefs map[structs.ResourceReference]struct{}) {
	ag.HTTPRoutes.ForEachKey(func(ref structs.ResourceReference) bool {
		if _, ok := seenRefs[ref]; !ok {
			ag.Upstreams.delete(&ref)
			ag.UpstreamsSet.delete(&ref)
			ag.HTTPRoutes.CancelWatch(ref)
		}
		return true
	})

	ag.TCPRoutes.ForEachKey(func(ref structs.ResourceReference) bool {
		if _, ok := seenRefs[ref]; !ok {
			ag.Upstreams.delete(&ref)
			ag.UpstreamsSet.delete(&ref)
			ag.TCPRoutes.CancelWatch(ref)
		}
		return true
	})

	ag.Certificates.ForEachKey(func(ref structs.ResourceReference) bool {
		if _, ok := seenRefs[ref]; !ok {
			ag.Certificates.CancelWatch(ref)
		}
		return true
	})

	ag.FileCertificates.ForEachKey(func(ref structs.ResourceReference) bool {
		if _, ok := seenRefs[ref]; !ok {
			ag.FileCertificates.CancelWatch(ref)
		}
		return true
	})

	// Before, only a route update stopped these watches. So the watches of
	// a detached route stayed until an update of another route.
	stopUnusedUpstreamWatches(ag)
}

// stopUnusedUpstreamWatches stops the discovery chain watch and the target
// watches of each upstream that no route uses.
func stopUnusedUpstreamWatches(ag *configSnapshotAPIGateway) {
	for upstreamID, cancelDiscoChain := range ag.WatchedDiscoveryChains {
		if ag.UpstreamsSet.hasUpstream(&upstreamID) {
			continue
		}

		for targetID, cancelUpstream := range ag.WatchedUpstreams[upstreamID] {
			cancelUpstream()
			delete(ag.WatchedUpstreams[upstreamID], targetID)
			delete(ag.WatchedUpstreamEndpoints[upstreamID], targetID)
			ag.stopPeerTargetWatch(targetID)
		}

		cancelDiscoChain()
		delete(ag.WatchedDiscoveryChains, upstreamID)
	}
}

// handleInlineCertConfigUpdate stores the certificate for the gateway
func (h *handlerAPIGateway) handleInlineCertConfigUpdate(_ context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	if resp.Entry == nil {
		return nil
	}

	cfg, ok := resp.Entry.(*structs.InlineCertificateConfigEntry)
	if !ok {
		return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
	}

	ref := structs.ResourceReference{
		Kind:           cfg.GetKind(),
		Name:           cfg.GetName(),
		EnterpriseMeta: *cfg.GetEnterpriseMeta(),
	}
	snap.APIGateway.Certificates.Set(ref, cfg)
	return nil
}

// handleFileCertConfigUpdate stores the paths of a certificate in files.
func handleFileCertConfigUpdate(u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	if resp.Entry == nil {
		return nil
	}
	cfg, ok := resp.Entry.(*structs.FileSystemCertificateConfigEntry)
	if !ok {
		return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
	}
	ref := structs.ResourceReference{Kind: cfg.GetKind(), Name: cfg.Name, EnterpriseMeta: cfg.EnterpriseMeta}
	snap.APIGateway.FileCertificates.Set(ref, cfg)
	return nil
}

// handleRouteConfigUpdate builds the list of upstreams for services on
// the route and watches the related discovery chains.
func (h *handlerAPIGateway) handleRouteConfigUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}
	if resp.Entry == nil {
		return nil
	}

	ref := structs.ResourceReference{
		Kind:           resp.Entry.GetKind(),
		Name:           resp.Entry.GetName(),
		EnterpriseMeta: *resp.Entry.GetEnterpriseMeta(),
	}

	parents, services, protocol, err := setRouteEntry(snap, &ref, resp.Entry)
	if err != nil {
		return err
	}

	seenUpstreamIDs := make(upstreamIDSet)
	upstreams := make(map[APIGatewayListenerKey]structs.Upstreams)
	for i := range services {
		service := &services[i]
		h.bindRouteService(snap, service, parents, protocol, upstreams)

		upstreamID := NewUpstreamIDFromServiceName(*service)
		seenUpstreamIDs.add(&upstreamID)
		if err := h.watchServiceChain(ctx, snap, service, &upstreamID); err != nil {
			return err
		}
	}

	for listener, set := range upstreams {
		snap.APIGateway.Upstreams.set(&ref, listener, set)
	}
	snap.APIGateway.UpstreamsSet.set(&ref, seenUpstreamIDs)

	// Stop the watches of the upstreams and the discovery chains that no
	// route uses.
	stopUnusedUpstreamWatches(&snap.APIGateway)
	return nil
}

// setRouteEntry stores an http-route or a tcp-route config entry. It returns
// the parents of the route, its services and its protocol.
func setRouteEntry(snap *ConfigSnapshot, ref *structs.ResourceReference, entry structs.ConfigEntry) (parents []structs.ResourceReference, services []structs.ServiceName, protocol string, err error) {
	switch route := entry.(type) {
	case *structs.HTTPRouteConfigEntry:
		snap.APIGateway.HTTPRoutes.Set(*ref, route)
		for i := range route.Rules {
			for j := range route.Rules[i].Services {
				services = append(services, route.Rules[i].Services[j].ServiceName())
			}
		}
		return route.Parents, services, protocolHTTP, nil
	case *structs.TCPRouteConfigEntry:
		snap.APIGateway.TCPRoutes.Set(*ref, route)
		for i := range route.Services {
			services = append(services, route.Services[i].ServiceName())
		}
		return route.Parents, services, protocolTCP, nil
	default:
		return nil, nil, "", fmt.Errorf("invalid type for config entry: %T", entry)
	}
}

// bindRouteService adds an upstream of the service to each listener that a
// parent of the route refers to. The upstream has the protocol of the route,
// so that Envoy uses that protocol on the listener.
func (h *handlerAPIGateway) bindRouteService(snap *ConfigSnapshot, service *structs.ServiceName, parents []structs.ResourceReference, protocol string, upstreams map[APIGatewayListenerKey]structs.Upstreams) {
	for name := range snap.APIGateway.Listeners {
		listener := snap.APIGateway.Listeners[name]
		bound := false
		for i := range parents {
			if h.referenceIsForListener(&parents[i], &listener, snap) {
				bound = true
				break
			}
		}
		if !bound {
			continue
		}

		upstream := structs.Upstream{
			DestinationName:      service.Name,
			DestinationNamespace: service.NamespaceOrDefault(),
			DestinationPartition: service.PartitionOrDefault(),
			LocalBindPort:        listener.Port,
			Config: map[string]any{
				protocolConfigKey: protocol,
			},
		}
		listenerKey := APIGatewayListenerKeyFromListener(&listener)
		upstreams[listenerKey] = append(upstreams[listenerKey], upstream)
	}
}

// watchServiceChain watches the discovery chain of a service on a route.
func (h *handlerAPIGateway) watchServiceChain(ctx context.Context, snap *ConfigSnapshot, service *structs.ServiceName, upstreamID *UpstreamID) error {
	watchOpts := discoveryChainWatchOpts{
		id:         *upstreamID,
		name:       service.Name,
		namespace:  service.NamespaceOrDefault(),
		partition:  service.PartitionOrDefault(),
		datacenter: h.source.Datacenter,
	}
	if err := (*handlerUpstreams)(h).watchDiscoveryChain(ctx, snap, &watchOpts); err != nil {
		return fmt.Errorf("failed to watch discovery chain for %s: %w", upstreamID, err)
	}
	return nil
}

func (h *handlerAPIGateway) recompileDiscoveryChains(snap *ConfigSnapshot) error {
	synthesizedChains := map[UpstreamID]*structs.CompiledDiscoveryChain{}

	for name := range snap.APIGateway.Listeners {
		listener := snap.APIGateway.Listeners[name]
		// Skip a listener that has no bound listener, or that is not in a
		// valid state. After the bound listener arrives, this runs again.
		boundListener, ok := snap.APIGateway.BoundListeners[name]
		if !ok || !snap.APIGateway.GatewayConfig.ListenerIsReady(name) {
			continue
		}

		// Make a synthesized discovery chain for each service.
		services, upstreams, compiled, err := snap.APIGateway.synthesizeChains(h.logger, h.source.Datacenter, &listener, boundListener)
		if err != nil {
			// A bad listener must not stop the other listeners of the gateway.
			h.logger.Warn("ignoring API gateway listener", "listener", name, "error", err)
			continue
		}
		// Skip the listener if it has no upstreams.
		if len(upstreams) == 0 {
			continue
		}

		for i := range services {
			service := &services[i]
			id := NewUpstreamIDFromServiceName(structs.NewServiceName(service.Name, &service.EnterpriseMeta))
			if compiled[i].ServiceName != service.Name {
				return fmt.Errorf("compiled discovery chain for %s does not match service %s", compiled[i].ServiceName, id)
			}
			synthesizedChains[id] = compiled[i]
		}
	}

	// Merge in the additional discovery chains.
	maps.Copy(snap.APIGateway.DiscoveryChain, synthesizedChains)
	return nil
}

// referenceIsForListener returns true if the resource reference targets the
// listener. The kind and the name must match the api-gateway config entry
// that holds the listener. The reference must have no section name, or the
// name of the listener as its section name.
func (h *handlerAPIGateway) referenceIsForListener(ref *structs.ResourceReference, listener *structs.APIGatewayListener, snap *ConfigSnapshot) bool {
	if ref.Kind != structs.APIGateway && ref.Kind != "" {
		return false
	}
	if ref.Name != snap.APIGateway.GatewayConfig.Name {
		return false
	}
	return ref.SectionName == "" || ref.SectionName == listener.Name
}

// watchIngressLeafCert starts the leaf certificate watch again, after the
// gateway config arrives. The gateway needs a leaf certificate as a client
// certificate, also without TLS. So this does not examine the TLS setting.
func (h *handlerAPIGateway) watchIngressLeafCert(ctx context.Context, snap *ConfigSnapshot) error {
	if !snap.APIGateway.GatewayConfigLoaded {
		return nil
	}

	if snap.APIGateway.LeafCertWatchCancel != nil {
		snap.APIGateway.LeafCertWatchCancel()
	}
	leafCtx, cancel := context.WithCancel(ctx)
	err := h.dataSources.LeafCertificate.Notify(leafCtx, &leafcert.ConnectCALeafRequest{
		Datacenter:     h.source.Datacenter,
		Token:          h.token,
		Service:        h.service,
		EnterpriseMeta: h.proxyID.EnterpriseMeta,
	}, leafWatchID, h.ch)
	if err != nil {
		cancel()
		return err
	}
	snap.APIGateway.LeafCertWatchCancel = cancel
	return nil
}
