// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package extensionruntime makes the runtime configs of the Envoy extensions
// of a proxy.
package extensionruntime

import (
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/envoyextensions/extensioncommon"
)

// GetRuntimeConfigurations returns the runtime configs of the Envoy
// extensions of the snapshot, for each service.
func GetRuntimeConfigurations(cfgSnap *proxycfg.ConfigSnapshot) map[api.CompoundServiceName][]extensioncommon.RuntimeConfig {
	rd := &runtimeData{
		extensions: make(map[api.CompoundServiceName][]api.EnvoyExtension),
		upstreams:  make(map[api.CompoundServiceName]*extensioncommon.UpstreamData),
		configs:    make(map[api.CompoundServiceName][]extensioncommon.RuntimeConfig),
		protocol:   proxyConfigProtocol(cfgSnap.Proxy.Config),
	}

	trustDomain := ""
	if cfgSnap.Roots != nil {
		trustDomain = cfgSnap.Roots.TrustDomain
	}

	//nolint:exhaustive // The other kinds have no extensions.
	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		rd.kind = api.ServiceKindConnectProxy
		rd.addConnectProxyUpstreams(cfgSnap, trustDomain)
		rd.addLocalExtensions(cfgSnap)
	case structs.ServiceKindTerminatingGateway:
		rd.kind = api.ServiceKindTerminatingGateway
		rd.addTerminatingGatewayServices(cfgSnap, trustDomain)
	}

	rd.addRemoteExtensions()
	return rd.configs
}

// runtimeData is the data that GetRuntimeConfigurations collects.
type runtimeData struct {
	kind       api.ServiceKind
	protocol   string
	extensions map[api.CompoundServiceName][]api.EnvoyExtension
	upstreams  map[api.CompoundServiceName]*extensioncommon.UpstreamData
	configs    map[api.CompoundServiceName][]extensioncommon.RuntimeConfig
}

// addConnectProxyUpstreams adds the extensions and the upstream data of the
// upstreams of a connect proxy.
func (rd *runtimeData) addConnectProxyUpstreams(cfgSnap *proxycfg.ConfigSnapshot, trustDomain string) {
	outgoingKindByService, vipForService := upstreamKindsAndVIPs(cfgSnap)

	// TODO(peering): also use PeerUpstreamEndpoints, not only DiscoveryChain
	// These are the discovery chains of the upstreams that have the Envoy Extensions of the local service.
	for uid, chain := range cfgSnap.ConnectProxy.DiscoveryChain {
		compoundServiceName := upstreamIDToCompoundServiceName(&uid)
		rd.extensions[compoundServiceName] = convertEnvoyExtensions(chain.EnvoyExtensions)

		primarySNI := connect.ServiceSNI(uid.Name, "", chain.Namespace, chain.Partition, cfgSnap.Datacenter, trustDomain)
		snis := make(map[string]struct{})
		for _, t := range chain.Targets {
			// SNI isn't set for peered services. We don't support peered services yet.
			if t.SNI != "" {
				snis[t.SNI] = struct{}{}
			}
		}

		outgoingKind, ok := outgoingKindByService[compoundServiceName]
		if !ok {
			outgoingKind = api.ServiceKindConnectProxy
		}

		rd.upstreams[compoundServiceName] = &extensioncommon.UpstreamData{
			PrimarySNI:        primarySNI,
			SNIs:              snis,
			VIP:               vipForService[compoundServiceName],
			EnvoyID:           uid.EnvoyID(),
			OutgoingProxyKind: outgoingKind,
		}
	}
}

// upstreamKindsAndVIPs returns the kind and the virtual IP of each upstream
// service of a connect proxy. It reads them from the first instance of the
// service. A typical service has no kind in the result.
func upstreamKindsAndVIPs(cfgSnap *proxycfg.ConfigSnapshot) (
	kinds map[api.CompoundServiceName]api.ServiceKind,
	vips map[api.CompoundServiceName]string,
) {
	kinds = make(map[api.CompoundServiceName]api.ServiceKind)
	vips = make(map[api.CompoundServiceName]string)
	for uid, upstreamData := range cfgSnap.ConnectProxy.WatchedUpstreamEndpoints {
		sn := upstreamIDToCompoundServiceName(&uid)
		for _, serviceNodes := range upstreamData {
			svc := firstService(serviceNodes)
			if svc == nil {
				continue
			}
			vip := svc.TaggedAddresses[structs.TaggedAddressVirtualIP].Address
			if _, ok := vips[sn]; vip != "" && !ok {
				vips[sn] = vip
			}
			// Keep the kind of the upstream. A typical service has no kind
			// here. The caller uses ServiceKindConnectProxy for it.
			if svc.Kind != structs.ServiceKindTypical {
				kinds[sn] = api.ServiceKind(svc.Kind)
			}
		}
	}
	return kinds, vips
}

// firstService returns the service of the first node that has one, or nil.
func firstService(nodes structs.CheckServiceNodes) *structs.NodeService {
	for _, n := range nodes {
		if n.Service != nil {
			return n.Service
		}
	}
	return nil
}

// addLocalExtensions adds the runtime configs of the extensions of the local
// service of a connect proxy.
func (rd *runtimeData) addLocalExtensions(cfgSnap *proxycfg.ConfigSnapshot) {
	// Add the extensions of the local service to the RuntimeConfig. This applies only to
	// connect-proxies. An extension is global or belongs to one service. So the extensions never
	// change the Envoy resources of a terminating gateway for the local service (not for upstreams).
	localSvc := api.CompoundServiceName{
		Name:      cfgSnap.Proxy.DestinationServiceName,
		Namespace: cfgSnap.ProxyID.NamespaceOrDefault(),
		Partition: cfgSnap.ProxyID.PartitionOrEmpty(),
	}
	rd.configs[localSvc] = []extensioncommon.RuntimeConfig{}
	for _, ext := range convertEnvoyExtensions(cfgSnap.Proxy.EnvoyExtensions) {
		rd.configs[localSvc] = append(rd.configs[localSvc], extensioncommon.RuntimeConfig{
			EnvoyExtension:        ext,
			ServiceName:           localSvc,
			IsSourcedFromUpstream: false,
			Upstreams:             rd.upstreams,
			Kind:                  rd.kind,
			Protocol:              rd.protocol,
		})
	}
}

// addTerminatingGatewayServices adds the extensions and the upstream data of
// the services of a terminating gateway.
func (rd *runtimeData) addTerminatingGatewayServices(cfgSnap *proxycfg.ConfigSnapshot, trustDomain string) {
	for svc, c := range cfgSnap.TerminatingGateway.ServiceConfigs {
		compoundServiceName := serviceNameToCompoundServiceName(svc)
		rd.extensions[compoundServiceName] = convertEnvoyExtensions(c.EnvoyExtensions)

		primarySNI := connect.ServiceSNI(svc.Name, "", svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, trustDomain)
		envoyID := proxycfg.NewUpstreamIDFromServiceName(svc)

		snis := map[string]struct{}{primarySNI: {}}
		if resolver, hasResolver := cfgSnap.TerminatingGateway.ServiceResolvers[svc]; hasResolver {
			for subsetName := range resolver.Subsets {
				sni := connect.ServiceSNI(svc.Name, subsetName, svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, trustDomain)
				snis[sni] = struct{}{}
			}
		}

		rd.upstreams[compoundServiceName] = &extensioncommon.UpstreamData{
			PrimarySNI:        primarySNI,
			SNIs:              snis,
			EnvoyID:           envoyID.EnvoyID(),
			OutgoingProxyKind: api.ServiceKindTerminatingGateway,
		}
	}
}

// addRemoteExtensions adds the runtime configs of the extensions of the remote
// upstreams of the local service. This applies only to the extensions that
// can apply to remote proxies.
func (rd *runtimeData) addRemoteExtensions() {
	for svc, exts := range rd.extensions {
		rd.configs[svc] = []extensioncommon.RuntimeConfig{}
		for _, ext := range exts {
			if !appliesToRemoteDownstreams(ext) {
				continue
			}
			rd.configs[svc] = append(rd.configs[svc], extensioncommon.RuntimeConfig{
				EnvoyExtension:        ext,
				Kind:                  rd.kind,
				ServiceName:           svc,
				IsSourcedFromUpstream: true,
				Upstreams:             rd.upstreams,
				Protocol:              rd.protocol,
			})
		}
	}
}

func serviceNameToCompoundServiceName(svc structs.ServiceName) api.CompoundServiceName {
	return api.CompoundServiceName{
		Name:      svc.Name,
		Partition: svc.PartitionOrDefault(),
		Namespace: svc.NamespaceOrDefault(),
	}
}

func upstreamIDToCompoundServiceName(uid *proxycfg.UpstreamID) api.CompoundServiceName {
	return api.CompoundServiceName{
		Name:      uid.Name,
		Partition: uid.PartitionOrDefault(),
		Namespace: uid.NamespaceOrDefault(),
	}
}

func convertEnvoyExtensions(structExtensions structs.EnvoyExtensions) []api.EnvoyExtension {
	return structExtensions.ToAPI()
}

func proxyConfigProtocol(cfg map[string]any) string {
	if p, exists := cfg["protocol"]; exists {
		if protocol, ok := p.(string); ok {
			return protocol
		}
	}
	return ""
}

// appliesToRemoteDownstreams returns true if the extension must apply to the remote downstream proxies of the
// service of the extension. Then it applies not only to the local proxy. In GetRuntimeConfigurations, this
// tells if the extension applies to the local proxy (a downstream of the configured service).
//
// Now only the AWS Lambda extension and the extension that verifies upstreams can apply to downstream proxies.
//
// See the docs of extensioncommon.RuntimeConfig.IsSourcedFromUpstream and UpstreamEnvoyExtender. This check is a
// safety step. Code can make an extension that is not permitted with the UpstreamEnvoyExtender by mistake.
// Then this check does not give it the upstream extension configuration.
func appliesToRemoteDownstreams(extension api.EnvoyExtension) bool {
	return extension.Name == api.BuiltinAWSLambdaExtension || extension.Name == api.BuiltinValidateExtension
}
