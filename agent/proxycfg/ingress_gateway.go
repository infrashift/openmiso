// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package proxycfg

import (
	"context"
	"fmt"

	"github.com/infrashift/openmiso/agent/leafcert"
	"github.com/infrashift/openmiso/agent/proxycfg/internal/watch"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

type handlerIngressGateway struct {
	handlerState
}

func (s *handlerIngressGateway) initialize(ctx context.Context) (ConfigSnapshot, error) {
	snap := newConfigSnapshotFromServiceInstance(&s.serviceInstance, &s.stateConfig)
	// Watch for root changes
	err := s.dataSources.CARoots.Notify(ctx, &structs.DCSpecificRequest{
		Datacenter:   s.source.Datacenter,
		QueryOptions: structs.QueryOptions{Token: s.token},
		Source:       *s.source,
	}, rootsWatchID, s.ch)
	if err != nil {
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

	// Watch this ingress gateway's config entry
	err = s.dataSources.ConfigEntry.Notify(ctx, &structs.ConfigEntryQuery{
		Kind:           structs.IngressGateway,
		Name:           s.service,
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, gatewayConfigWatchID, s.ch)
	if err != nil {
		return snap, err
	}

	// Watch the ingress-gateway's list of upstreams
	err = s.dataSources.GatewayServices.Notify(ctx, &structs.ServiceSpecificRequest{
		Datacenter:     s.source.Datacenter,
		QueryOptions:   structs.QueryOptions{Token: s.token},
		ServiceName:    s.service,
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, gatewayServicesWatchID, s.ch)
	if err != nil {
		return snap, err
	}

	snap.IngressGateway.WatchedDiscoveryChains = make(map[UpstreamID]context.CancelFunc)
	snap.IngressGateway.DiscoveryChain = make(map[UpstreamID]*structs.CompiledDiscoveryChain)
	snap.IngressGateway.WatchedUpstreams = make(map[UpstreamID]map[string]context.CancelFunc)
	snap.IngressGateway.WatchedUpstreamEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	snap.IngressGateway.WatchedGateways = make(map[UpstreamID]map[string]context.CancelFunc)
	snap.IngressGateway.WatchedGatewayEndpoints = make(map[UpstreamID]map[string]structs.CheckServiceNodes)
	snap.IngressGateway.WatchedLocalGWEndpoints = watch.NewMap[string, structs.CheckServiceNodes]()
	snap.IngressGateway.Listeners = make(map[IngressListenerKey]structs.IngressListener)
	snap.IngressGateway.UpstreamPeerTrustBundles = watch.NewMap[string, *pbpeering.PeeringTrustBundle]()
	snap.IngressGateway.PeerUpstreamEndpoints = watch.NewMap[UpstreamID, structs.CheckServiceNodes]()
	snap.IngressGateway.PeerUpstreamEndpointsUseHostnames = make(map[UpstreamID]struct{})
	return snap, nil
}

func (s *handlerIngressGateway) handleUpdate(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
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
	case gatewayConfigWatchID:
		return s.handleGatewayConfig(ctx, u, snap)
	case gatewayServicesWatchID:
		return s.handleGatewayServices(ctx, u, snap)
	default:
		return (*handlerUpstreams)(s).handleUpdateUpstreams(ctx, u, snap)
	}
}

// handleGatewayConfig reads the config entry of the ingress gateway.
func (s *handlerIngressGateway) handleGatewayConfig(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	resp, ok := u.Result.(*structs.ConfigEntryResponse)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	// Set this also for an empty response. Then the snapshot knows that the
	// watch exists, and it does not wait for a config entry that is not there.
	snap.IngressGateway.GatewayConfigLoaded = true

	// An empty response comes before the first entry, or after an operator
	// deletes the entry. Then remove the settings of the old entry, so that
	// the gateway does not keep them.
	ig := &snap.IngressGateway
	ig.TLSConfig = structs.GatewayTLSConfig{}
	ig.Defaults = structs.IngressServiceConfig{}
	ig.Listeners = make(map[IngressListenerKey]structs.IngressListener)
	if resp.Entry == nil {
		return nil
	}
	gatewayConf, ok := resp.Entry.(*structs.IngressGatewayConfigEntry)
	if !ok {
		return fmt.Errorf("invalid type for config entry: %T", resp.Entry)
	}

	ig.TLSConfig = gatewayConf.TLS
	if gatewayConf.Defaults != nil {
		ig.Defaults = *gatewayConf.Defaults
	}

	// Keep the config of each listener from the config entry. Then the
	// "upstreams" types do not have to carry the listener config. The map is
	// new, so a removed listener goes out of it.
	for _, l := range gatewayConf.Listeners {
		key := IngressListenerKeyFromListener(l)
		ig.Listeners[key] = l
	}

	return s.watchIngressLeafCert(ctx, snap)
}

// handleGatewayServices reads the upstreams of the ingress gateway. It starts
// a watch for each upstream and stops the watches of the old upstreams.
func (s *handlerIngressGateway) handleGatewayServices(ctx context.Context, u UpdateEvent, snap *ConfigSnapshot) error {
	services, ok := u.Result.(*structs.IndexedGatewayServices)
	if !ok {
		return fmt.Errorf("invalid type for response: %T", u.Result)
	}

	var hosts []string
	watchedSvcs := make(map[UpstreamID]struct{})
	upstreamsMap := make(map[IngressListenerKey]structs.Upstreams)
	for _, service := range services.Services {
		up := makeUpstream(service)
		uid, err := s.watchUpstreamChain(ctx, snap, &up)
		if err != nil {
			return err
		}
		watchedSvcs[uid] = struct{}{}

		hosts = append(hosts, service.Hosts...)

		id := IngressListenerKeyFromGWService(service)
		upstreamsMap[id] = append(upstreamsMap[id], up)
	}

	snap.IngressGateway.Upstreams = upstreamsMap
	snap.IngressGateway.UpstreamsSet = watchedSvcs
	snap.IngressGateway.Hosts = hosts
	snap.IngressGateway.HostsSet = true

	cancelOldIngressChains(snap, watchedSvcs)

	return s.watchIngressLeafCert(ctx, snap)
}

// watchUpstreamChain starts the watch of the discovery chain of the upstream
// u. It returns the ID of the upstream.
func (s *handlerIngressGateway) watchUpstreamChain(ctx context.Context, snap *ConfigSnapshot, u *structs.Upstream) (UpstreamID, error) {
	uid := NewUpstreamID(u)

	// TODO(peering): give destination_peer here.
	watchOpts := discoveryChainWatchOpts{
		id:         uid,
		name:       u.DestinationName,
		namespace:  u.DestinationNamespace,
		partition:  u.DestinationPartition,
		datacenter: s.source.Datacenter,
	}
	hu := &handlerUpstreams{handlerState: s.handlerState}
	if err := hu.watchDiscoveryChain(ctx, snap, &watchOpts); err != nil {
		return uid, fmt.Errorf("failed to watch discovery chain for %s: %w", uid, err)
	}
	return uid, nil
}

// cancelOldIngressChains stops the watches of the discovery chains and the
// targets of each upstream that is not in watchedSvcs.
func cancelOldIngressChains(snap *ConfigSnapshot, watchedSvcs map[UpstreamID]struct{}) {
	for uid, cancelFn := range snap.IngressGateway.WatchedDiscoveryChains {
		if _, ok := watchedSvcs[uid]; ok {
			continue
		}
		for targetID, cancelUpstreamFn := range snap.IngressGateway.WatchedUpstreams[uid] {
			delete(snap.IngressGateway.WatchedUpstreams[uid], targetID)
			delete(snap.IngressGateway.WatchedUpstreamEndpoints[uid], targetID)
			cancelUpstreamFn()
			snap.IngressGateway.stopPeerTargetWatch(targetID)
		}

		cancelFn()
		delete(snap.IngressGateway.WatchedDiscoveryChains, uid)
	}
}

// Note: Ingress gateways are always bound to ports and never unix sockets.
// This means LocalBindPort is the only possibility
func makeUpstream(g *structs.GatewayService) structs.Upstream {
	upstream := structs.Upstream{
		DestinationName:      g.Service.Name,
		DestinationNamespace: g.Service.NamespaceOrDefault(),
		DestinationPartition: g.Service.PartitionOrDefault(),
		LocalBindPort:        g.Port,
		IngressHosts:         g.Hosts,
		// Give the protocol of the ingress listener config. Then the Envoy
		// listener must use that protocol.
		Config: map[string]interface{}{
			protocolConfigKey: g.Protocol,
		},
	}

	return upstream
}

func (s *handlerIngressGateway) watchIngressLeafCert(ctx context.Context, snap *ConfigSnapshot) error {
	// Note that we DON'T test for TLS.enabled because we need a leaf cert for the
	// gateway even without TLS to use as a client cert.
	if !snap.IngressGateway.GatewayConfigLoaded || !snap.IngressGateway.HostsSet {
		return nil
	}

	// Watch the leaf cert
	if snap.IngressGateway.LeafCertWatchCancel != nil {
		snap.IngressGateway.LeafCertWatchCancel()
	}
	ctx, cancel := context.WithCancel(ctx)
	err := s.dataSources.LeafCertificate.Notify(ctx, &leafcert.ConnectCALeafRequest{
		Datacenter:     s.source.Datacenter,
		Token:          s.token,
		Service:        s.service,
		DNSSAN:         s.generateIngressDNSSANs(snap),
		EnterpriseMeta: s.proxyID.EnterpriseMeta,
	}, leafWatchID, s.ch)
	if err != nil {
		cancel()
		return err
	}
	snap.IngressGateway.LeafCertWatchCancel = cancel

	return nil
}

// connectTLSServingEnabled returns true if the gateway or at least one of its
// listeners enables Connect TLS.
func connectTLSServingEnabled(snap *ConfigSnapshot) bool {
	if snap.IngressGateway.TLSConfig.Enabled {
		return true
	}

	for _, l := range snap.IngressGateway.Listeners {
		if l.TLS != nil && l.TLS.Enabled {
			return true
		}
	}
	return false
}

func (s *handlerIngressGateway) generateIngressDNSSANs(snap *ConfigSnapshot) []string {
	// Update the leaf cert watch with wildcard entries for the DNS domains and
	// the custom hostnames of the service. When only some listeners enable TLS,
	// the code still loads the DNS SANs of all the upstreams. A limit to the
	// upstreams of the TLS listeners makes the code more complex. The names
	// are wildcards also. So one certificate for the whole proxy, for each
	// upstream, is simpler.
	if !connectTLSServingEnabled(snap) {
		return nil
	}

	var dnsNames []string
	namespaces := make(map[string]struct{})
	for _, upstreams := range snap.IngressGateway.Upstreams {
		for i := range upstreams {
			namespaces[upstreams[i].DestinationNamespace] = struct{}{}
		}
	}

	// TODO(partitions): find how to update these for partitions.
	for ns := range namespaces {
		// DNS resolves the default namespace in a special way, so this code
		// also does.
		if ns == structs.IntentionDefaultNamespace {
			ns = ""
		} else {
			ns += "."
		}

		dnsNames = append(dnsNames,
			fmt.Sprintf("*.ingress.%s%s", ns, s.dnsConfig.Domain),
			fmt.Sprintf("*.ingress.%s%s.%s", ns, s.source.Datacenter, s.dnsConfig.Domain))
		if s.dnsConfig.AltDomain != "" {
			dnsNames = append(dnsNames,
				fmt.Sprintf("*.ingress.%s%s", ns, s.dnsConfig.AltDomain),
				fmt.Sprintf("*.ingress.%s%s.%s", ns, s.source.Datacenter, s.dnsConfig.AltDomain))
		}
	}

	dnsNames = append(dnsNames, snap.IngressGateway.Hosts...)

	return dnsNames
}
