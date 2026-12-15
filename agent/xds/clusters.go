// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	envoy_aggregate_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/clusters/aggregate/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	envoy_upstreams_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	envoy_type_v3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/proxycfg"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

const (
	meshGatewayExportedClusterNamePrefix = "exported~"

	// localhostIPv4 is the default address of the local application.
	localhostIPv4 = "127.0.0.1"

	// protocolHTTP2 and protocolGRPC are the protocols that need the HTTP/2
	// options on the upstream cluster.
	protocolHTTP2 = "http2"
	protocolGRPC  = "grpc"

	// protocolHTTP is the protocol of HTTP/1.1 services.
	protocolHTTP = "http"

	// passthroughConnectTimeout is the connect timeout of a passthrough
	// cluster.
	passthroughConnectTimeout = 5 * time.Second

	// hostnameDNSRefreshRate is the DNS refresh rate of a cluster with host
	// name endpoints.
	hostnameDNSRefreshRate = 10 * time.Second
)

// usesHTTP2 tells if the protocol needs the HTTP/2 options on the upstream
// cluster.
func usesHTTP2(protocol string) bool {
	return protocol == protocolHTTP2 || protocol == protocolGRPC
}

// makeADSEDSClusterConfig returns the EDS config of a cluster that gets its
// endpoints from the aggregated discovery service.
func makeADSEDSClusterConfig() *envoy_cluster_v3.Cluster_EdsClusterConfig {
	return &envoy_cluster_v3.Cluster_EdsClusterConfig{
		EdsConfig: &envoy_core_v3.ConfigSource{
			ResourceApiVersion: envoy_core_v3.ApiVersion_V3,
			ConfigSourceSpecifier: &envoy_core_v3.ConfigSource_Ads{
				Ads: &envoy_core_v3.AggregatedConfigSource{},
			},
		},
	}
}

// makeNoPanicThresholdLbConfig returns a load balancer config without the
// healthy panic threshold.
func makeNoPanicThresholdLbConfig() *envoy_cluster_v3.Cluster_CommonLbConfig {
	return &envoy_cluster_v3.Cluster_CommonLbConfig{
		HealthyPanicThreshold: &envoy_type_v3.Percent{
			Value: 0, // disable panic threshold
		},
	}
}

// clustersFromSnapshot returns the xDS API form of the "clusters" in the snapshot.
func (s *ResourceGenerator) clustersFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	res, err := s.clustersFromSnapshotOfKind(cfgSnap)
	if err != nil {
		return nil, err
	}
	timeout, err := parseXDSFetchTimeout(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Envoy then uses its default.
		s.Logger.Warn("ignoring xds_fetch_timeout_ms", "error", err)
		return res, nil
	}
	applyXDSFetchTimeout(res, timeout)
	return res, nil
}

func (s *ResourceGenerator) clustersFromSnapshotOfKind(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	switch cfgSnap.Kind {
	case structs.ServiceKindConnectProxy:
		return s.clustersFromSnapshotConnectProxy(cfgSnap)
	case structs.ServiceKindTerminatingGateway:
		return s.clustersFromSnapshotTerminatingGateway(cfgSnap)
	case structs.ServiceKindMeshGateway:
		return s.clustersFromSnapshotMeshGateway(cfgSnap)
	case structs.ServiceKindIngressGateway:
		return s.clustersFromSnapshotIngressGateway(cfgSnap)
	case structs.ServiceKindAPIGateway:
		return s.clustersFromSnapshotAPIGateway(cfgSnap)
	default:
		return nil, fmt.Errorf("invalid service kind: %v", cfgSnap.Kind)
	}
}

// clustersFromSnapshotConnectProxy returns the xDS API form of the
// "clusters" (upstreams) in the snapshot.
func (s *ResourceGenerator) clustersFromSnapshotConnectProxy(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	// This size is a lower bound.
	clusters := make([]proto.Message, 0, len(cfgSnap.ConnectProxy.DiscoveryChain)+1)

	// Include the "app" cluster for the public listener
	appCluster, err := s.makeAppCluster(cfgSnap, xdscommon.LocalAppClusterName, "", cfgSnap.Proxy.LocalServicePort)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, appCluster)

	passthroughs, err := connectProxyPassthroughClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, passthroughs...)

	chainClusters, err := s.connectProxyChainClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, chainClusters...)

	peerClusters, err := s.connectProxyPeerClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, peerClusters...)
	clusters = append(clusters, s.jwtProviderClusters(cfgSnap)...)

	queryClusters, err := s.connectProxyPreparedQueryClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, queryClusters...)
	return append(clusters, s.exposePathClusters(cfgSnap)...), nil
}

// connectProxyPassthroughClusters returns the passthrough clusters of a
// transparent proxy. It returns nil for the other proxy modes.
func connectProxyPassthroughClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap.Proxy.Mode != structs.ProxyModeTransparent {
		return nil, nil
	}
	passthroughs, err := makePassthroughClusters(cfgSnap)
	if err != nil {
		return nil, fmt.Errorf("failed to make passthrough clusters for transparent proxy: %w", err)
	}
	return passthroughs, nil
}

// connectProxyChainClusters returns the clusters of the discovery chains of
// the upstreams.
func (s *ResourceGenerator) connectProxyChainClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	// NOTE: When this function skips a chain, endpoints.go must also skip that
	// chain. Then the sets of endpoints agree with the sets of clusters.
	for uid, chain := range cfgSnap.ConnectProxy.DiscoveryChain {
		upstream, skip := cfgSnap.ConnectProxy.GetUpstream(&uid, &cfgSnap.ProxyID.EnterpriseMeta)
		if skip {
			continue
		}

		upstreamClusters, err := s.makeUpstreamClustersForDiscoveryChain(&uid, upstream, chain, cfgSnap, false)
		if err != nil {
			return nil, err
		}
		for _, cluster := range upstreamClusters {
			clusters = append(clusters, cluster)
		}
	}
	return clusters, nil
}

// connectProxyPeerClusters returns the clusters of the upstreams that cluster
// peers export.
func (s *ResourceGenerator) connectProxyPeerClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	// NOTE: When this function skips an upstream, endpoints.go must also skip
	// that upstream. Then the sets of endpoints agree with the sets of clusters.
	for _, uid := range cfgSnap.ConnectProxy.PeeredUpstreamIDs() {
		upstream, skip := cfgSnap.ConnectProxy.GetUpstream(&uid, &cfgSnap.ProxyID.EnterpriseMeta)
		if skip {
			continue
		}

		peerMeta, found := cfgSnap.ConnectProxy.UpstreamPeerMeta(&uid)
		if !found {
			s.Logger.Warn("failed to fetch upstream peering metadata for cluster", "uid", uid)
		}
		cfg := s.getAndModifyUpstreamConfigForPeeredListener(&uid, upstream, peerMeta)

		upstreamCluster, err := s.makeUpstreamClusterForPeerService(&uid, &cfg, peerMeta, cfgSnap)
		if err != nil {
			return nil, err
		}
		clusters = append(clusters, upstreamCluster)
	}
	return clusters, nil
}

// jwtProviderClusters returns a cluster for each JWT provider with a remote
// JWKS.
func (s *ResourceGenerator) jwtProviderClusters(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var clusters []proto.Message
	for _, prov := range cfgSnap.JWTProviders {
		// A local provider does not need a cluster.
		if prov.JSONWebKeySet == nil || prov.JSONWebKeySet.Remote == nil {
			continue
		}

		cluster, err := makeJWTProviderCluster(prov)
		if err != nil {
			s.Logger.Warn("failed to make jwt-provider cluster", "provider name", prov.Name, "error", err)
			continue
		}
		clusters = append(clusters, cluster)
	}
	return clusters
}

// connectProxyPreparedQueryClusters returns the clusters of the prepared query
// upstreams.
func (s *ResourceGenerator) connectProxyPreparedQueryClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	for i := range cfgSnap.Proxy.Upstreams {
		u := &cfgSnap.Proxy.Upstreams[i]
		if u.DestinationType != structs.UpstreamDestTypePreparedQuery {
			continue
		}

		upstreamCluster, err := s.makeUpstreamClusterForPreparedQuery(u, cfgSnap)
		if err != nil {
			return nil, err
		}
		clusters = append(clusters, upstreamCluster)
	}
	return clusters, nil
}

// exposePathClusters returns a local app cluster for each exposed path with a
// port that is not the service port. When Expose.Checks is true, the paths
// include the paths of the health checks.
func (s *ResourceGenerator) exposePathClusters(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	cfgSnap.Proxy.Expose.Finalize()
	// Use a copy, so that the append does not write into the snapshot.
	paths := slices.Clone(cfgSnap.Proxy.Expose.Paths)
	if cfgSnap.Proxy.Expose.Checks {
		paths = append(paths, s.exposeCheckPaths(cfgSnap, "cluster")...)
	}

	var clusters []proto.Message
	for _, path := range paths {
		// The service port has the app cluster already.
		if path.LocalPathPort == cfgSnap.Proxy.LocalServicePort {
			continue
		}
		c, err := s.makeAppCluster(cfgSnap, makeExposeClusterName(path.LocalPathPort), path.Protocol, path.LocalPathPort)
		if err != nil {
			s.Logger.Warn("failed to make local cluster", "path", path.Path, "error", err)
			continue
		}
		clusters = append(clusters, c)
	}
	return clusters
}

// exposeCheckPaths returns the exposed paths of the health checks of the
// service. The resource is the type of resource in the log message.
func (s *ResourceGenerator) exposeCheckPaths(cfgSnap *proxycfg.ConfigSnapshot, resource string) []structs.ExposePath {
	psid := structs.NewServiceID(cfgSnap.Proxy.DestinationServiceID, &cfgSnap.ProxyID.EnterpriseMeta)
	checks := cfgSnap.ConnectProxy.WatchedServiceChecks[psid]
	paths := make([]structs.ExposePath, 0, len(checks))
	for i := range checks {
		p, err := parseCheckPath(&checks[i])
		if err != nil {
			s.Logger.Warn("failed to create "+resource+" for", "check", checks[i].CheckID, "error", err)
			continue
		}
		paths = append(paths, p)
	}
	return paths
}

func makeJWTProviderCluster(p *structs.JWTProviderConfigEntry) (*envoy_cluster_v3.Cluster, error) {
	if p.JSONWebKeySet == nil || p.JSONWebKeySet.Remote == nil {
		return nil, fmt.Errorf("cannot create JWKS cluster for non-remote JWKS. Provider Name: %s", p.Name)
	}
	hostname, scheme, port, err := parseJWTRemoteURL(p.JSONWebKeySet.Remote.URI)
	if err != nil {
		return nil, err
	}

	discoveryType := makeJWKSDiscoveryClusterType(p.JSONWebKeySet.Remote)
	cluster := &envoy_cluster_v3.Cluster{
		Name:                 makeJWKSClusterName(p.Name),
		ClusterDiscoveryType: discoveryType,
		DnsLookupFamily:      jwksDNSLookupFamily(discoveryType.Type),
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: makeJWKSClusterName(p.Name),
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{
				{
					LbEndpoints: []*envoy_endpoint_v3.LbEndpoint{
						makeEndpoint(hostname, port),
					},
				},
			},
		},
	}

	if c := p.JSONWebKeySet.Remote.JWKSCluster; c != nil {
		connectTimeout := int64(c.ConnectTimeout / time.Second)
		if connectTimeout > 0 {
			cluster.ConnectTimeout = &durationpb.Duration{Seconds: connectTimeout}
		}
	}

	if scheme == "https" {
		jwksTLSContext, err := makeUpstreamTLSTransportSocket(
			&envoy_tls_v3.UpstreamTlsContext{
				CommonTlsContext: &envoy_tls_v3.CommonTlsContext{
					ValidationContextType: &envoy_tls_v3.CommonTlsContext_ValidationContext{
						ValidationContext: makeJWTCertValidationContext(p.JSONWebKeySet.Remote.JWKSCluster),
					},
				},
			},
		)
		if err != nil {
			return nil, err
		}

		cluster.TransportSocket = jwksTLSContext
	}
	return cluster, nil
}

// jwksDNSLookupFamily returns the DNS lookup family of a JWKS cluster. The
// Envoy default AUTO prefers IPv6. LOGICAL_DNS uses ALL, so Envoy tries both
// families. STRICT_DNS prefers IPv4, because ALL adds each address as a host.
func jwksDNSLookupFamily(t envoy_cluster_v3.Cluster_DiscoveryType) envoy_cluster_v3.Cluster_DnsLookupFamily {
	switch t {
	case envoy_cluster_v3.Cluster_LOGICAL_DNS:
		return envoy_cluster_v3.Cluster_ALL
	case envoy_cluster_v3.Cluster_STRICT_DNS:
		return envoy_cluster_v3.Cluster_V4_PREFERRED
	default:
		// A STATIC, EDS or ORIGINAL_DST cluster does no DNS lookup.
		return envoy_cluster_v3.Cluster_AUTO
	}
}

func makeJWKSDiscoveryClusterType(r *structs.RemoteJWKS) *envoy_cluster_v3.Cluster_Type {
	// The default is STRICT_DNS. The zero value is STATIC, and Envoy rejects a
	// STATIC cluster with a host name.
	ct := &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_STRICT_DNS}
	if r == nil || r.JWKSCluster == nil {
		return ct
	}

	switch r.JWKSCluster.DiscoveryType {
	case structs.DiscoveryTypeStatic:
		ct.Type = envoy_cluster_v3.Cluster_STATIC
	case structs.DiscoveryTypeLogicalDNS:
		ct.Type = envoy_cluster_v3.Cluster_LOGICAL_DNS
	case structs.DiscoveryTypeEDS:
		ct.Type = envoy_cluster_v3.Cluster_EDS
	case structs.DiscoveryTypeOriginalDST:
		ct.Type = envoy_cluster_v3.Cluster_ORIGINAL_DST
	default:
		// structs.DiscoveryTypeStrictDNS and an empty value use the default.
		ct.Type = envoy_cluster_v3.Cluster_STRICT_DNS
	}
	return ct
}

func makeJWTCertValidationContext(p *structs.JWKSCluster) *envoy_tls_v3.CertificateValidationContext {
	vc := &envoy_tls_v3.CertificateValidationContext{}
	if p == nil || p.TLSCertificates == nil {
		return vc
	}

	if tc := p.TLSCertificates.TrustedCA; tc != nil {
		vc.TrustedCa = makeJWTTrustedCADataSource(tc)
	}

	if pi := p.TLSCertificates.CaCertificateProviderInstance; pi != nil {
		vc.CaCertificateProviderInstance = &envoy_tls_v3.CertificateProviderPluginInstance{
			InstanceName:    pi.InstanceName,
			CertificateName: pi.CertificateName,
		}
	}

	return vc
}

// makeJWTTrustedCADataSource returns the data source of a trusted CA. A CA can
// have more than one source. Then the last source in this order wins: the file
// name, the environment variable, the inline string and the inline bytes.
func makeJWTTrustedCADataSource(tc *structs.JWKSTLSCertTrustedCA) *envoy_core_v3.DataSource {
	ds := &envoy_core_v3.DataSource{}
	switch {
	case len(tc.InlineBytes) > 0:
		ds.Specifier = &envoy_core_v3.DataSource_InlineBytes{InlineBytes: tc.InlineBytes}
	case tc.InlineString != "":
		ds.Specifier = &envoy_core_v3.DataSource_InlineString{InlineString: tc.InlineString}
	case tc.EnvironmentVariable != "":
		ds.Specifier = &envoy_core_v3.DataSource_EnvironmentVariable{EnvironmentVariable: tc.EnvironmentVariable}
	case tc.Filename != "":
		ds.Specifier = &envoy_core_v3.DataSource_Filename{Filename: tc.Filename}
	}
	return ds
}

// parseJWTRemoteURL splits the URI into the domain, the scheme and the port.
// When the URI has no port, the port is 80 for http and 443 for https.
func parseJWTRemoteURL(uri string) (hostname, scheme string, port int, err error) {
	u, err := url.ParseRequestURI(uri)
	if err != nil {
		return "", "", 0, err
	}

	if u.Port() != "" {
		port, err = parsePort(u.Port())
		if err != nil {
			return "", "", port, err
		}
	}

	if port == 0 {
		port = 80
		if u.Scheme == "https" {
			port = 443
		}
	}

	return u.Hostname(), u.Scheme, port, nil
}

func makeExposeClusterName(destinationPort int) string {
	return fmt.Sprintf("exposed_cluster_%d", destinationPort)
}

// makePassthroughClusters returns the passthrough clusters of a transparent
// proxy. The first cluster is for destinations outside of the Consul catalog.
// It is a plain TCP proxy. The other clusters are for destinations in the
// mesh, which need certificates for mTLS. All the clusters use the Envoy
// ORIGINAL_DST listener filter. It sends the traffic to the original
// destination address (before the iptables redirect).
func makePassthroughClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	// This size is an upper bound.
	clusters := make([]proto.Message, 0, len(cfgSnap.ConnectProxy.PassthroughUpstreams)+1)

	if meshConf := cfgSnap.MeshConfig(); meshConf == nil ||
		!meshConf.TransparentProxy.MeshDestinationsOnly {
		clusters = append(clusters, makeOriginalDstCluster(OriginalDestinationClusterName))
	}

	chainClusters, err := makeChainPassthroughClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, chainClusters...)

	destClusters, err := makeDestinationPassthroughClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	return append(clusters, destClusters...), nil
}

// makeOriginalDstCluster returns an ORIGINAL_DST cluster with the name.
func makeOriginalDstCluster(name string) *envoy_cluster_v3.Cluster {
	return &envoy_cluster_v3.Cluster{
		Name: name,
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{
			Type: envoy_cluster_v3.Cluster_ORIGINAL_DST,
		},
		LbPolicy:       envoy_cluster_v3.Cluster_CLUSTER_PROVIDED,
		ConnectTimeout: durationpb.New(passthroughConnectTimeout),
	}
}

// makeChainPassthroughClusters returns a passthrough cluster for each target
// of a discovery chain that has passthrough upstreams.
func makeChainPassthroughClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	for uid, chain := range cfgSnap.ConnectProxy.DiscoveryChain {
		targetMap, ok := cfgSnap.ConnectProxy.PassthroughUpstreams[uid]
		if !ok {
			continue
		}

		for targetID := range targetMap {
			c, err := makeChainPassthroughCluster(cfgSnap, chain, targetID)
			if err != nil {
				return nil, err
			}
			clusters = append(clusters, c)
		}
	}
	return clusters, nil
}

// makeChainPassthroughCluster returns the passthrough cluster of a target of
// a discovery chain.
func makeChainPassthroughCluster(
	cfgSnap *proxycfg.ConfigSnapshot,
	chain *structs.CompiledDiscoveryChain,
	targetID string,
) (*envoy_cluster_v3.Cluster, error) {
	uid := proxycfg.NewUpstreamIDFromTargetID(targetID)
	sni := connect.ServiceSNI(
		uid.Name, "", uid.NamespaceOrDefault(), uid.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)

	// The passthrough prefix makes the name different from the name of the
	// usual cluster of the same upstream.
	c := makeOriginalDstCluster("passthrough~" + sni)
	if discoTarget, ok := chain.Targets[targetID]; ok && discoTarget.ConnectTimeout > 0 {
		c.ConnectTimeout = durationpb.New(discoTarget.ConnectTimeout)
	}

	transportSocket, err := makeMTLSTransportSocket(cfgSnap, &uid, sni)
	if err != nil {
		return nil, err
	}
	c.TransportSocket = transportSocket
	return c, nil
}

// makeDestinationPassthroughClusters returns a cluster for each address of
// each destination of the upstreams.
func makeDestinationPassthroughClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	err := cfgSnap.ConnectProxy.DestinationsUpstream.ForEachKeyE(func(uid proxycfg.UpstreamID) error {
		svcConfig, ok := cfgSnap.ConnectProxy.DestinationsUpstream.Get(uid)
		if !ok || svcConfig.Destination == nil {
			return nil
		}

		// One Cluster per Destination Address
		for _, address := range svcConfig.Destination.Addresses {
			name := clusterNameForDestination(cfgSnap, uid.Name, address, uid.NamespaceOrDefault(), uid.PartitionOrDefault())
			c, err := makeDestinationPassthroughCluster(cfgSnap, &uid, name)
			if err != nil {
				return err
			}
			clusters = append(clusters, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return clusters, nil
}

// makeDestinationPassthroughCluster returns the EDS cluster of an address of
// a destination.
func makeDestinationPassthroughCluster(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid *proxycfg.UpstreamID,
	name string,
) (*envoy_cluster_v3.Cluster, error) {
	c := &envoy_cluster_v3.Cluster{
		Name:                 name,
		AltStatName:          name,
		ConnectTimeout:       durationpb.New(passthroughConnectTimeout),
		CommonLbConfig:       makeNoPanicThresholdLbConfig(),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_EDS},
		EdsClusterConfig:     makeADSEDSClusterConfig(),
		// EDS supplies the endpoints.
		// An empty config enables outlier detection with the default config.
		OutlierDetection: &envoy_cluster_v3.OutlierDetection{},
	}

	// The terminating gateway matches on the cluster name as the SNI.
	transportSocket, err := makeMTLSTransportSocket(cfgSnap, uid, name)
	if err != nil {
		return nil, err
	}
	c.TransportSocket = transportSocket
	return c, nil
}

func makeMTLSTransportSocket(cfgSnap *proxycfg.ConfigSnapshot, uid *proxycfg.UpstreamID, sni string) (*envoy_core_v3.TransportSocket, error) {
	spiffeID := connect.SpiffeIDService{
		Host:       cfgSnap.Roots.TrustDomain,
		Partition:  uid.PartitionOrDefault(),
		Namespace:  uid.NamespaceOrDefault(),
		Datacenter: cfgSnap.Datacenter,
		Service:    uid.Name,
	}
	return makeUpstreamMTLSSocket(cfgSnap, cfgSnap.RootPEMs(), sni, sni, []string{spiffeID.URI().String()})
}

// makeUpstreamMTLSSocket returns the mTLS transport socket of an upstream
// cluster. The socket presents the leaf certificate of the proxy, and it
// verifies that the upstream has one of the SANs.
func makeUpstreamMTLSSocket(
	cfgSnap *proxycfg.ConfigSnapshot,
	rootPEMs, clusterName, sni string,
	sans []string,
) (*envoy_core_v3.TransportSocket, error) {
	commonTLSContext := makeCommonTLSContext(
		cfgSnap.Leaf(),
		rootPEMs,
		makeTLSParametersFromProxyTLSConfig(cfgSnap.MeshConfigTLSOutgoing()),
	)
	if err := injectSANMatcher(commonTLSContext, sans...); err != nil {
		return nil, fmt.Errorf("failed to inject SAN matcher rules for cluster %q: %w", clusterName, err)
	}
	return makeUpstreamTLSTransportSocket(&envoy_tls_v3.UpstreamTlsContext{
		CommonTlsContext: commonTLSContext,
		Sni:              sni,
	})
}

func clusterNameForDestination(cfgSnap *proxycfg.ConfigSnapshot, name, address, namespace, partition string) string {
	name = destinationSpecificServiceName(name, address)
	sni := connect.ServiceSNI(name, "", namespace, partition, cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain)

	// Prefixed with destination to distinguish from non-passthrough clusters for the same upstream.
	return "destination." + sni
}

func destinationSpecificServiceName(name, address string) string {
	address = strings.ReplaceAll(address, ":", "-")
	address = strings.ReplaceAll(address, ".", "-")
	return fmt.Sprintf("%s.%s", address, name)
}

// clustersFromSnapshotMeshGateway returns the xDS API form of the
// "clusters" for a mesh gateway. These are 1 cluster for each remote
// datacenter, and 1 cluster for each service subset.
func (s *ResourceGenerator) clustersFromSnapshotMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	keys := cfgSnap.MeshGateway.GatewayKeys()

	// The allocated count is a lower bound. The code adds the clusters of
	// all the subsets later.
	// 1 cluster for each remote datacenter or partition
	// 1 cluster for each local service
	// 1 cluster for each unique peer server (control plane traffic)
	clusters := make([]proto.Message, 0, len(keys)+len(cfgSnap.MeshGateway.ServiceGroups)+len(cfgSnap.MeshGateway.PeerServers))
	clusters = append(clusters, s.meshGatewayRemoteClusters(cfgSnap, keys)...)
	clusters = append(clusters, s.meshGatewayWANFederationClusters(cfgSnap, keys)...)
	clusters = append(clusters, s.meshGatewayPeeringServerClusters(cfgSnap)...)

	// The clusters of each service and subset.
	c, err := s.makeGatewayServiceClusters(cfgSnap, cfgSnap.MeshGateway.ServiceGroups, cfgSnap.MeshGateway.ServiceResolvers)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, c...)

	// The clusters for the traffic to the imported peer services.
	c, err = s.makeGatewayOutgoingClusterPeeringServiceClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, c...)

	// The clusters of each target of all the exported discovery chains.
	c, err = s.makeExportedUpstreamClustersForMeshGateway(cfgSnap)
	if err != nil {
		return nil, err
	}
	clusters = append(clusters, c...)

	// One cluster for each unique peer server, for control plane traffic.
	c, err = s.makePeerServerClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	return append(clusters, c...), nil
}

// meshGatewayRemoteClusters returns a cluster for each remote datacenter or
// partition.
func (s *ResourceGenerator) meshGatewayRemoteClusters(cfgSnap *proxycfg.ConfigSnapshot, keys []proxycfg.GatewayKey) []proto.Message {
	var clusters []proto.Message
	for _, key := range keys {
		if key.Matches(cfgSnap.Datacenter, cfgSnap.ProxyID.PartitionOrDefault()) {
			continue // skip local
		}

		opts := clusterOpts{
			name:              connect.GatewaySNI(key.Datacenter, key.Partition, cfgSnap.Roots.TrustDomain),
			hostnameEndpoints: cfgSnap.MeshGateway.HostnameDatacenters[key.String()],
			isRemote:          true,
		}
		clusters = append(clusters, s.makeGatewayCluster(cfgSnap, &opts))
	}
	return clusters
}

// meshGatewayWANFederationClusters returns the server clusters of WAN
// federation. It returns nil when the gateway does not do WAN federation.
func (s *ResourceGenerator) meshGatewayWANFederationClusters(cfgSnap *proxycfg.ConfigSnapshot, keys []proxycfg.GatewayKey) []proto.Message {
	if !cfgSnap.ProxyID.InDefaultPartition() ||
		cfgSnap.ServiceMeta[structs.MetaWANFederationKey] != "1" ||
		cfgSnap.ServerSNIFn == nil {
		return nil
	}

	var clusters []proto.Message
	// Add all the remote wildcard datacenter mappings for servers.
	for _, key := range keys {
		hostnameEndpoints := cfgSnap.MeshGateway.HostnameDatacenters[key.String()]

		// For the local DC, this cluster is for traffic from a remote DC to a
		// local server. HostnameDatacenters has gateway addresses, so it
		// does not apply here.
		if key.Datacenter == cfgSnap.Datacenter {
			hostnameEndpoints = nil
		}
		opts := clusterOpts{
			name:              cfgSnap.ServerSNIFn(key.Datacenter, ""),
			hostnameEndpoints: hostnameEndpoints,
			isRemote:          !key.Matches(cfgSnap.Datacenter, cfgSnap.ProxyID.PartitionOrDefault()),
		}
		clusters = append(clusters, s.makeGatewayCluster(cfgSnap, &opts))
	}

	// For the local datacenter, add a cluster for each local server.
	for _, srv := range meshGatewayLocalServers(cfgSnap) {
		opts := clusterOpts{
			name: cfgSnap.ServerSNIFn(cfgSnap.Datacenter, srv.Node.Node),
		}
		clusters = append(clusters, s.makeGatewayCluster(cfgSnap, &opts))
	}
	return clusters
}

// meshGatewayPeeringServerClusters returns one cluster for the local servers,
// for the peers that dial them through the mesh gateways. The cluster
// balances the load across the local servers. A peer cannot address one
// server.
func (s *ResourceGenerator) meshGatewayPeeringServerClusters(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	if cfg := cfgSnap.MeshConfig(); !cfg.PeerThroughMeshGateways() {
		return nil
	}

	// Only the local leader can handle peering control-plane traffic. Read
	// replicas are never Raft voters, so do not route to them.
	if !haveVoters(meshGatewayLocalServers(cfgSnap)) {
		return nil
	}
	opts := clusterOpts{
		name: connect.PeeringServerSAN(cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain),
	}
	return []proto.Message{s.makeGatewayCluster(cfgSnap, &opts)}
}

func haveVoters(servers structs.CheckServiceNodes) bool {
	for _, srv := range servers {
		if isReplica := srv.Service.Meta["read_replica"]; isReplica == "true" {
			continue
		}
		return true
	}
	return false
}

func (s *ResourceGenerator) makePeerServerClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap.Kind != structs.ServiceKindMeshGateway {
		return nil, fmt.Errorf("unsupported gateway kind %q", cfgSnap.Kind)
	}

	clusters := make([]proto.Message, 0, len(cfgSnap.MeshGateway.PeerServers))

	// The peer server names have the SNI format:
	// server.<datacenter>.peering.<trust-domain>
	for name, servers := range cfgSnap.MeshGateway.PeerServers {
		if len(servers.Addresses) == 0 {
			continue
		}

		var cluster *envoy_cluster_v3.Cluster
		if servers.UseCDS {
			// Use strict DNS. Logical DNS permits only one host, so many
			// gateways with host names make an invalid cluster.
			cluster = s.makeExternalHostnameCluster(cfgSnap, &clusterOpts{
				name:      name,
				addresses: servers.Addresses,
			}, envoy_cluster_v3.Cluster_STRICT_DNS)
		} else {
			cluster = s.makeGatewayCluster(cfgSnap, &clusterOpts{
				name: name,
			})
		}
		clusters = append(clusters, cluster)
	}

	return clusters, nil
}

// clustersFromSnapshotTerminatingGateway returns the xDS API form of the
// "clusters" for a terminating gateway. It includes 1 cluster for each
// Destination of this terminating gateway.
func (s *ResourceGenerator) clustersFromSnapshotTerminatingGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	res := []proto.Message{}
	gwClusters, err := s.makeGatewayServiceClusters(cfgSnap, cfgSnap.TerminatingGateway.ServiceGroups, cfgSnap.TerminatingGateway.ServiceResolvers)
	if err != nil {
		return nil, err
	}
	res = append(res, gwClusters...)

	destClusters, err := s.makeDestinationClusters(cfgSnap)
	if err != nil {
		return nil, err
	}
	res = append(res, destClusters...)

	return res, nil
}

func (s *ResourceGenerator) makeGatewayServiceClusters(
	cfgSnap *proxycfg.ConfigSnapshot,
	services map[structs.ServiceName]structs.CheckServiceNodes,
	resolvers map[structs.ServiceName]*structs.ServiceResolverConfigEntry,
) ([]proto.Message, error) {
	switch cfgSnap.Kind {
	case structs.ServiceKindTerminatingGateway, structs.ServiceKindMeshGateway:
	default:
		return nil, fmt.Errorf("unsupported gateway kind %q", cfgSnap.Kind)
	}

	clusters := make([]proto.Message, 0, len(services))
	for svc, nodes := range services {
		svcClusters, err := s.makeGatewayClustersForService(cfgSnap, svc, nodes, resolvers[svc])
		if err != nil {
			return nil, err
		}
		clusters = append(clusters, svcClusters...)
	}
	return clusters, nil
}

// makeGatewayClustersForService returns the cluster of a service of a
// gateway, and a cluster for each subset of the service resolver.
func (s *ResourceGenerator) makeGatewayClustersForService(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	nodes structs.CheckServiceNodes,
	resolver *structs.ServiceResolverConfigEntry,
) ([]proto.Message, error) {
	if resolver == nil {
		// Use a zero value resolver with no timeout and no subsets
		resolver = &structs.ServiceResolverConfigEntry{}
	}

	// Only a terminating gateway gets the endpoints with host names. A mesh
	// gateway routes to services in the mesh, which do not have host names.
	var hostnameEndpoints structs.CheckServiceNodes
	if cfgSnap.Kind == structs.ServiceKindTerminatingGateway {
		hostnameEndpoints = cfgSnap.TerminatingGateway.HostnameServices[svc]
	}

	var isRemote bool
	if len(nodes) > 0 {
		isRemote = !cfgSnap.Locality.Matches(nodes[0].Node.Datacenter, nodes[0].Node.PartitionOrDefault())
	}
	isHTTP2 := s.gatewayServiceUsesHTTP2(cfgSnap, svc)

	opts := clusterOpts{
		name:              connect.ServiceSNI(svc.Name, "", svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain),
		hostnameEndpoints: hostnameEndpoints,
		connectTimeout:    resolver.ConnectTimeout,
		isRemote:          isRemote,
	}
	cluster, err := s.makeGatewayServiceCluster(cfgSnap, &opts, svc, resolver.LoadBalancer, isHTTP2)
	if err != nil {
		return nil, err
	}

	subsetClusters, err := s.makeGatewaySubsetClusters(cfgSnap, svc, resolver, &opts, isHTTP2)
	if err != nil {
		return nil, err
	}
	return append([]proto.Message{cluster}, subsetClusters...), nil
}

// makeGatewaySubsetClusters returns a cluster for each subset of the service
// resolver. The subset clusters get the timeout and the locality of base.
func (s *ResourceGenerator) makeGatewaySubsetClusters(
	cfgSnap *proxycfg.ConfigSnapshot,
	svc structs.ServiceName,
	resolver *structs.ServiceResolverConfigEntry,
	base *clusterOpts,
	isHTTP2 bool,
) ([]proto.Message, error) {
	clusters := make([]proto.Message, 0, len(resolver.Subsets))
	for name, subset := range resolver.Subsets {
		hostnames, err := s.filterSubsetEndpoints(&subset, base.hostnameEndpoints)
		if err != nil {
			return nil, err
		}

		opts := clusterOpts{
			name:              connect.ServiceSNI(svc.Name, name, svc.NamespaceOrDefault(), svc.PartitionOrDefault(), cfgSnap.Datacenter, cfgSnap.Roots.TrustDomain),
			hostnameEndpoints: hostnames,
			onlyPassing:       subset.OnlyPassing,
			connectTimeout:    base.connectTimeout,
			isRemote:          base.isRemote,
		}
		cluster, err := s.makeGatewayServiceCluster(cfgSnap, &opts, svc, resolver.LoadBalancer, isHTTP2)
		if err != nil {
			return nil, err
		}
		clusters = append(clusters, cluster)
	}
	return clusters, nil
}

// makeGatewayServiceCluster returns a gateway cluster for a service, with the
// gateway add-ons. When isHTTP2 is true, the cluster also gets the HTTP/2
// protocol options.
func (s *ResourceGenerator) makeGatewayServiceCluster(
	cfgSnap *proxycfg.ConfigSnapshot,
	opts *clusterOpts,
	svc structs.ServiceName,
	lb *structs.LoadBalancer,
	isHTTP2 bool,
) (*envoy_cluster_v3.Cluster, error) {
	cluster := s.makeGatewayCluster(cfgSnap, opts)
	if err := s.injectGatewayServiceAddons(cfgSnap, cluster, svc, lb); err != nil {
		return nil, err
	}
	if isHTTP2 {
		if err := s.setHTTP2ProtocolOptions(cluster); err != nil {
			return nil, err
		}
	}
	return cluster, nil
}

// gatewayServiceUsesHTTP2 tells if the terminating gateway config of the
// service sets the http2 or the grpc protocol.
func (s *ResourceGenerator) gatewayServiceUsesHTTP2(cfgSnap *proxycfg.ConfigSnapshot, svc structs.ServiceName) bool {
	svcConfig, ok := cfgSnap.TerminatingGateway.ServiceConfigs[svc]
	if !ok {
		return false
	}
	upstreamCfg, err := structs.ParseUpstreamConfig(svcConfig.ProxyConfig)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse", "upstream", svc, "error", err)
	}
	return usesHTTP2(upstreamCfg.Protocol)
}

func (s *ResourceGenerator) makeGatewayOutgoingClusterPeeringServiceClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap.Kind != structs.ServiceKindMeshGateway {
		return nil, fmt.Errorf("unsupported gateway kind %q", cfgSnap.Kind)
	}

	var clusters []proto.Message
	for _, serviceGroups := range cfgSnap.MeshGateway.PeeringServices {
		for sn, serviceGroup := range serviceGroups {
			if len(serviceGroup.Nodes) == 0 {
				continue
			}

			cluster, err := s.makePeeringServiceGatewayCluster(cfgSnap, sn, &serviceGroup)
			if err != nil {
				return nil, err
			}
			clusters = append(clusters, cluster)
		}
	}

	return clusters, nil
}

// makePeeringServiceGatewayCluster returns the cluster of a mesh gateway, for
// the traffic to a service that a peer exports. serviceGroup must have nodes.
func (s *ResourceGenerator) makePeeringServiceGatewayCluster(
	cfgSnap *proxycfg.ConfigSnapshot,
	sn structs.ServiceName,
	serviceGroup *proxycfg.PeeringServiceValue,
) (*envoy_cluster_v3.Cluster, error) {
	node := serviceGroup.Nodes[0]
	if node.Service == nil {
		return nil, fmt.Errorf("couldn't get SNI for peered service %s", sn.String())
	}
	// This uses the SNI of the cluster peer that accepted the peering. So the remote mesh
	// gateway can find the difference between an exported service and the
	// usual mesh gateway route for a service.
	opts := clusterOpts{
		name:     node.Service.Connect.PeerMeta.PrimarySNI(),
		isRemote: true,
	}
	if serviceGroup.UseCDS {
		opts.hostnameEndpoints = serviceGroup.Nodes
	}
	cluster := s.makeGatewayCluster(cfgSnap, &opts)

	// Without CDS, makeGatewayCluster makes an EDS cluster.
	if serviceGroup.UseCDS {
		// The DNS discovery type of the gateway config does not apply here.
		// TODO: make it configurable?
		configureClusterWithHostnames(s.Logger, cluster, "", serviceGroup.Nodes, true /*isRemote*/, false /*onlyPassing*/)
	}
	return cluster, nil
}

func (s *ResourceGenerator) makeDestinationClusters(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	serviceConfigs := cfgSnap.TerminatingGateway.ServiceConfigs

	clusters := make([]proto.Message, 0, len(cfgSnap.TerminatingGateway.DestinationServices))

	for _, svcName := range cfgSnap.TerminatingGateway.ValidDestinations() {
		svcConfig := serviceConfigs[svcName]
		dest := svcConfig.Destination

		for _, address := range dest.Addresses {
			opts := clusterOpts{
				name: clusterNameForDestination(cfgSnap, svcName.Name, address, svcName.NamespaceOrDefault(), svcName.PartitionOrDefault()),
				addresses: []structs.ServiceAddress{
					{
						Address: address,
						Port:    dest.Port,
					},
				},
			}

			var cluster *envoy_cluster_v3.Cluster
			if structs.IsIP(address) {
				cluster = s.makeExternalIPCluster(cfgSnap, &opts)
			} else {
				cluster = s.makeExternalHostnameCluster(cfgSnap, &opts, envoy_cluster_v3.Cluster_LOGICAL_DNS)
			}
			if err := s.injectGatewayDestinationAddons(cfgSnap, cluster, svcName); err != nil {
				return nil, err
			}
			clusters = append(clusters, cluster)
		}
	}
	return clusters, nil
}

func (s *ResourceGenerator) injectGatewayServiceAddons(cfgSnap *proxycfg.ConfigSnapshot, c *envoy_cluster_v3.Cluster, svc structs.ServiceName, lb *structs.LoadBalancer) error {
	switch cfgSnap.Kind {
	case structs.ServiceKindMeshGateway:
		// A hash based LB config does not apply to mesh gateways. It examines
		// HTTP attributes, and mesh gateways do not decrypt traffic.
		if lb.IsHashBased() {
			return nil
		}
	case structs.ServiceKindTerminatingGateway:
		// The TLS context, so that the gateway starts TLS to the cluster.
		if mapping, ok := cfgSnap.TerminatingGateway.GatewayServices[svc]; ok {
			if err := setGatewayTLSOrigination(c, &mapping); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	if err := injectLBToCluster(lb, c); err != nil {
		return fmt.Errorf("failed to apply load balancer configuration to cluster %q: %w", c.Name, err)
	}
	return nil
}

// setGatewayTLSOrigination sets the TLS context of a terminating gateway
// cluster from the CA file of the gateway service. It does nothing when the
// service has no CA file.
func setGatewayTLSOrigination(c *envoy_cluster_v3.Cluster, mapping *structs.GatewayService) error {
	if mapping.CAFile == "" {
		return nil
	}
	tlsContext := &envoy_tls_v3.UpstreamTlsContext{
		CommonTlsContext: makeCommonTLSContextFromFiles(mapping.CAFile, mapping.CertFile, mapping.KeyFile),
	}
	if mapping.SNI != "" {
		tlsContext.Sni = mapping.SNI
		if err := injectSANMatcher(tlsContext.CommonTlsContext, mapping.SNI); err != nil {
			return fmt.Errorf("failed to inject SNI matcher into TLS context: %w", err)
		}
	}

	transportSocket, err := makeUpstreamTLSTransportSocket(tlsContext)
	if err != nil {
		return err
	}
	c.TransportSocket = transportSocket
	return nil
}

func (s *ResourceGenerator) injectGatewayDestinationAddons(cfgSnap *proxycfg.ConfigSnapshot, c *envoy_cluster_v3.Cluster, svc structs.ServiceName) error {
	if cfgSnap.Kind != structs.ServiceKindTerminatingGateway {
		return nil
	}
	// The TLS context, so that the gateway starts TLS to the cluster.
	mapping, ok := cfgSnap.TerminatingGateway.DestinationServices[svc]
	if !ok {
		return nil
	}
	return setGatewayTLSOrigination(c, &mapping)
}

func (s *ResourceGenerator) clustersFromSnapshotIngressGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	createdClusters := make(map[proxycfg.UpstreamID]bool)
	for listenerKey, upstreams := range cfgSnap.IngressGateway.Upstreams {
		for i := range upstreams {
			u := &upstreams[i]
			uid := proxycfg.NewUpstreamID(u)

			// Skip an upstream that has a cluster already. Many listeners can
			// refer to the same upstream, and one cluster is enough.
			if createdClusters[uid] {
				continue
			}

			chain, ok := cfgSnap.IngressGateway.DiscoveryChain[uid]
			if !ok {
				// This cannot occur.
				return nil, fmt.Errorf("no discovery chain for upstream %q", uid)
			}

			upstreamClusters, err := s.makeUpstreamClustersForDiscoveryChain(&uid, u, chain, cfgSnap, false)
			if err != nil {
				return nil, err
			}

			for _, c := range upstreamClusters {
				s.configIngressUpstreamCluster(c, cfgSnap, listenerKey, u)
				clusters = append(clusters, c)
			}
			createdClusters[uid] = true
		}
	}
	return clusters, nil
}

func (s *ResourceGenerator) clustersFromSnapshotAPIGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	var clusters []proto.Message
	createdClusters := make(map[proxycfg.UpstreamID]bool)
	readyListeners := getReadyListeners(cfgSnap)

	for _, readyListener := range readyListeners {
		for i := range readyListener.upstreams {
			upstream := &readyListener.upstreams[i]
			uid := proxycfg.NewUpstreamID(upstream)

			// Skip an upstream that has a cluster already. Many listeners can
			// refer to the same upstream, and one cluster is enough.
			if createdClusters[uid] {
				continue
			}

			// handlerAPIGateway.recompileDiscoveryChains compiles the chain.
			chain, ok := cfgSnap.APIGateway.DiscoveryChain[uid]
			if !ok {
				// This cannot occur.
				return nil, fmt.Errorf("no discovery chain for upstream %q", uid)
			}

			// Make the upstream clusters of the discovery chain.
			upstreamClusters, err := s.makeUpstreamClustersForDiscoveryChain(&uid, upstream, chain, cfgSnap, false)
			if err != nil {
				return nil, err
			}

			for _, cluster := range upstreamClusters {
				clusters = append(clusters, cluster)
			}

			createdClusters[uid] = true
		}
	}
	return clusters, nil
}

func (s *ResourceGenerator) configIngressUpstreamCluster(c *envoy_cluster_v3.Cluster, cfgSnap *proxycfg.ConfigSnapshot, listenerKey proxycfg.IngressListenerKey, u *structs.Upstream) {
	var threshold *envoy_cluster_v3.CircuitBreakers_Thresholds
	setThresholdLimit := func(limitType string, limit int) {
		if limit <= 0 {
			return
		}

		if threshold == nil {
			threshold = &envoy_cluster_v3.CircuitBreakers_Thresholds{}
		}

		switch limitType {
		case "max_connections":
			threshold.MaxConnections = makeUint32Value(limit)
		case "max_pending_requests":
			threshold.MaxPendingRequests = makeUint32Value(limit)
		case "max_requests":
			threshold.MaxRequests = makeUint32Value(limit)
		}
	}

	setThresholdLimit("max_connections", int(cfgSnap.IngressGateway.Defaults.MaxConnections))
	setThresholdLimit("max_pending_requests", int(cfgSnap.IngressGateway.Defaults.MaxPendingRequests))
	setThresholdLimit("max_requests", int(cfgSnap.IngressGateway.Defaults.MaxConcurrentRequests))

	// Adjust the limits for the upstream service. Get the listener and the
	// service config from the ingress gateway definition.
	var svc *structs.IngressService
	if lCfg, ok := cfgSnap.IngressGateway.Listeners[listenerKey]; ok {
		svc = findIngressServiceMatchingUpstream(lCfg, u)
	}

	if svc != nil {
		setThresholdLimit("max_connections", int(svc.MaxConnections))
		setThresholdLimit("max_pending_requests", int(svc.MaxPendingRequests))
		setThresholdLimit("max_requests", int(svc.MaxConcurrentRequests))
	}

	if threshold != nil {
		if c.CircuitBreakers == nil {
			// The aggregate cluster of a failover has no circuit breakers.
			c.CircuitBreakers = &envoy_cluster_v3.CircuitBreakers{}
		}
		c.CircuitBreakers.Thresholds = []*envoy_cluster_v3.CircuitBreakers_Thresholds{threshold}
	}

	// Configure the outlier detection for the upstream service.
	var override *structs.PassiveHealthCheck
	if svc != nil {
		override = svc.PassiveHealthCheck
	}
	outlierDetection := ToOutlierDetection(cfgSnap.IngressGateway.Defaults.PassiveHealthCheck, override, false)

	// A failover peering service has MaxEjectionPercent already. Keep it.
	if c.OutlierDetection != nil && c.OutlierDetection.MaxEjectionPercent != nil {
		outlierDetection.MaxEjectionPercent = &wrapperspb.UInt32Value{Value: c.OutlierDetection.MaxEjectionPercent.Value}
	}

	c.OutlierDetection = outlierDetection
}

func (s *ResourceGenerator) makeAppCluster(cfgSnap *proxycfg.ConfigSnapshot, name, pathProtocol string, port int) (*envoy_cluster_v3.Cluster, error) {
	cfg, err := ParseProxyConfig(cfgSnap.Proxy.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse Connect.Proxy.Config", "error", err)
	}

	// When the user overrides the local cluster config, decode it into an
	// Envoy cluster.
	if cfg.LocalClusterJSON != "" {
		return makeClusterFromUserConfig(cfg.LocalClusterJSON)
	}

	c := &envoy_cluster_v3.Cluster{
		Name:                 name,
		ConnectTimeout:       durationpb.New(time.Duration(cfg.LocalConnectTimeoutMs) * time.Millisecond),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_STATIC},
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{
				{
					LbEndpoints: []*envoy_endpoint_v3.LbEndpoint{
						localAppEndpoint(cfgSnap, port),
					},
				},
			},
		},
	}
	protocol := pathProtocol
	if protocol == "" {
		protocol = cfg.Protocol
	}
	if usesHTTP2(protocol) {
		if err := s.setHTTP2ProtocolOptions(c); err != nil {
			return nil, err
		}
	}
	if cfg.MaxInboundConnections > 0 {
		c.CircuitBreakers = &envoy_cluster_v3.CircuitBreakers{
			Thresholds: []*envoy_cluster_v3.CircuitBreakers_Thresholds{
				{
					MaxConnections: makeUint32Value(cfg.MaxInboundConnections),
				},
			},
		}
	}

	// A config parse error gives only the warning above, as for the listeners.
	return c, nil
}

// localAppEndpoint returns the endpoint of the local application: its socket
// path, or its address and the port.
func localAppEndpoint(cfgSnap *proxycfg.ConfigSnapshot, port int) *envoy_endpoint_v3.LbEndpoint {
	if cfgSnap.Proxy.LocalServiceSocketPath != "" {
		return makePipeEndpoint(cfgSnap.Proxy.LocalServiceSocketPath)
	}
	addr := cfgSnap.Proxy.LocalServiceAddress
	if addr == "" {
		addr = localhostIPv4
	}
	return makeEndpoint(addr, port)
}

func (s *ResourceGenerator) makeUpstreamClusterForPeerService(
	uid *proxycfg.UpstreamID,
	upstreamConfig *structs.UpstreamConfig,
	peerMeta structs.PeeringServiceMeta,
	cfgSnap *proxycfg.ConfigSnapshot,
) (*envoy_cluster_v3.Cluster, error) {
	upstreamsSnapshot, err := cfgSnap.ToConfigSnapshotUpstreams()
	if err != nil {
		return nil, err
	}

	tbs, ok := upstreamsSnapshot.UpstreamPeerTrustBundles.Get(uid.Peer)
	if !ok {
		// This cannot occur: the loop is over the upstreams that have trust
		// bundles.
		return nil, fmt.Errorf("trust bundle not ready for peer %s", uid.Peer)
	}
	clusterName := generatePeeredClusterName(uid, tbs)

	s.trace("generating cluster for", "cluster", clusterName)
	var c *envoy_cluster_v3.Cluster
	if upstreamConfig.EnvoyClusterJSON != "" {
		// The escape hatch cluster also gets the TLS config below.
		c, err = makeClusterFromUserConfig(upstreamConfig.EnvoyClusterJSON)
	} else {
		c, err = s.makePeerServiceCluster(uid, upstreamConfig, cfgSnap, clusterName)
	}
	if err != nil {
		return nil, err
	}

	rootPEMs := cfgSnap.RootPEMs()
	if uid.Peer != "" {
		rootPEMs = tbs.ConcatenatedRootPEMs()
	}

	// Enable upstream TLS with the client certificate of the config.
	transportSocket, err := makeUpstreamMTLSSocket(cfgSnap, rootPEMs, clusterName, peerMeta.PrimarySNI(), peerMeta.SpiffeID)
	if err != nil {
		return nil, err
	}
	c.TransportSocket = transportSocket
	return c, nil
}

// makePeerServiceCluster returns the cluster of an upstream service that a
// cluster peer exports, without the TLS context.
func (s *ResourceGenerator) makePeerServiceCluster(
	uid *proxycfg.UpstreamID,
	upstreamConfig *structs.UpstreamConfig,
	cfgSnap *proxycfg.ConfigSnapshot,
	clusterName string,
) (*envoy_cluster_v3.Cluster, error) {
	outlierDetection := ToOutlierDetection(upstreamConfig.PassiveHealthCheck, nil, true)
	// The health checks of services on cluster peers are not reliable: they
	// do not include service resolvers, splitters and routers. A
	// MaxEjectionPercent of 100% lets outlier detection eject the full
	// cluster.
	outlierDetection.MaxEjectionPercent = &wrapperspb.UInt32Value{Value: 100}

	c := &envoy_cluster_v3.Cluster{
		Name:           clusterName,
		ConnectTimeout: durationpb.New(time.Duration(upstreamConfig.ConnectTimeoutMs) * time.Millisecond),
		CommonLbConfig: makeNoPanicThresholdLbConfig(),
		CircuitBreakers: &envoy_cluster_v3.CircuitBreakers{
			Thresholds: makeThresholdsIfNeeded(upstreamConfig.Limits),
		},
		OutlierDetection: outlierDetection,
	}
	if usesHTTP2(upstreamConfig.Protocol) {
		if err := s.setHTTP2ProtocolOptions(c); err != nil {
			return nil, err
		}
	}

	hostnames := peerServiceHostnameEndpoints(cfgSnap, uid, upstreamConfig)
	if len(hostnames) == 0 {
		// No service instance has a host name. EDS supplies the endpoint IP
		// addresses.
		c.ClusterDiscoveryType = &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_EDS}
		c.EdsClusterConfig = makeADSEDSClusterConfig()
		return c, nil
	}
	// TODO: make the DNS discovery type configurable?
	configureClusterWithHostnames(s.Logger, c, "", hostnames, true /*isRemote*/, false /*onlyPassing*/)
	return c, nil
}

// peerServiceHostnameEndpoints returns the endpoints of a peer upstream when
// they have host names and Envoy must resolve them with DNS. It returns nil
// when the cluster can use EDS.
func peerServiceHostnameEndpoints(
	cfgSnap *proxycfg.ConfigSnapshot,
	uid *proxycfg.UpstreamID,
	upstreamConfig *structs.UpstreamConfig,
) structs.CheckServiceNodes {
	if _, ok := cfgSnap.ConnectProxy.PeerUpstreamEndpointsUseHostnames[*uid]; !ok {
		return nil
	}
	// With a local mesh gateway, the host names of the upstreams do not
	// matter. Without one, use CDS.
	if upstreamConfig.MeshGateway.Mode == structs.MeshGatewayModeLocal {
		return nil
	}
	ep, ok := cfgSnap.ConnectProxy.PeerUpstreamEndpoints.Get(*uid)
	if !ok {
		return nil
	}
	return ep
}

func (s *ResourceGenerator) makeUpstreamClusterForPreparedQuery(upstream *structs.Upstream, cfgSnap *proxycfg.ConfigSnapshot) (*envoy_cluster_v3.Cluster, error) {
	uid := proxycfg.NewUpstreamID(upstream)

	dc := upstream.Datacenter
	if dc == "" {
		dc = cfgSnap.Datacenter
	}
	sni := connect.UpstreamSNI(upstream, "", dc, cfgSnap.Roots.TrustDomain)

	cfg, err := structs.ParseUpstreamConfig(upstream.Config)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse", "upstream", uid, "error", err)
	}

	var c *envoy_cluster_v3.Cluster
	if cfg.EnvoyClusterJSON != "" {
		// The escape hatch cluster also gets the TLS config below.
		c, err = makeClusterFromUserConfig(cfg.EnvoyClusterJSON)
	} else {
		c, err = s.makePreparedQueryCluster(sni, &cfg)
	}
	if err != nil {
		return nil, err
	}

	spiffeIDs := preparedQuerySpiffeIDs(cfgSnap, cfgSnap.ConnectProxy.PreparedQueryEndpoints[uid])

	// Enable upstream TLS with the client certificate of the config.
	transportSocket, err := makeUpstreamMTLSSocket(cfgSnap, cfgSnap.RootPEMs(), sni, sni, spiffeIDs)
	if err != nil {
		return nil, err
	}
	c.TransportSocket = transportSocket
	return c, nil
}

// makePreparedQueryCluster returns the EDS cluster of a prepared query
// upstream, without the TLS context.
func (s *ResourceGenerator) makePreparedQueryCluster(sni string, cfg *structs.UpstreamConfig) (*envoy_cluster_v3.Cluster, error) {
	c := &envoy_cluster_v3.Cluster{
		Name:                 sni,
		ConnectTimeout:       durationpb.New(time.Duration(cfg.ConnectTimeoutMs) * time.Millisecond),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_EDS},
		EdsClusterConfig:     makeADSEDSClusterConfig(),
		CircuitBreakers: &envoy_cluster_v3.CircuitBreakers{
			Thresholds: makeThresholdsIfNeeded(cfg.Limits),
		},
		OutlierDetection: ToOutlierDetection(cfg.PassiveHealthCheck, nil, true),
	}
	if usesHTTP2(cfg.Protocol) {
		if err := s.setHTTP2ProtocolOptions(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// preparedQuerySpiffeIDs returns the unique SPIFFE IDs of the services of the
// endpoints of a prepared query.
func preparedQuerySpiffeIDs(cfgSnap *proxycfg.ConfigSnapshot, endpoints structs.CheckServiceNodes) []string {
	spiffeIDs := make([]string, 0, len(endpoints))
	seen := make(map[string]struct{}, len(endpoints))
	for _, e := range endpoints {
		id := fmt.Sprintf("%s/%s", e.Node.Datacenter, e.Service.CompoundServiceName())
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}

		name := e.Service.Proxy.DestinationServiceName
		if e.Service.Connect.Native {
			name = e.Service.Service
		}

		spiffeIDs = append(spiffeIDs, connect.SpiffeIDService{
			Host:       cfgSnap.Roots.TrustDomain,
			Namespace:  e.Service.NamespaceOrDefault(),
			Partition:  e.Service.PartitionOrDefault(),
			Datacenter: e.Node.Datacenter,
			Service:    name,
		}.URI().String())
	}
	return spiffeIDs
}

// finalizeUpstreamConfig returns a copy of raw with the defaults of the
// discovery chain: the protocol and the connect timeout.
func finalizeUpstreamConfig(raw *structs.UpstreamConfig, chain *structs.CompiledDiscoveryChain, connectTimeout time.Duration) structs.UpstreamConfig {
	cfg := *raw
	if cfg.Protocol == "" {
		cfg.Protocol = chain.Protocol
	}

	if cfg.Protocol == "" {
		cfg.Protocol = protocolTCP
	}

	if cfg.ConnectTimeoutMs == 0 {
		cfg.ConnectTimeoutMs = int(connectTimeout / time.Millisecond)
	}
	return cfg
}

func (s *ResourceGenerator) makeUpstreamClustersForDiscoveryChain(
	uid *proxycfg.UpstreamID,
	upstream *structs.Upstream,
	chain *structs.CompiledDiscoveryChain,
	cfgSnap *proxycfg.ConfigSnapshot,
	forMeshGateway bool,
) ([]*envoy_cluster_v3.Cluster, error) {
	if chain == nil {
		return nil, fmt.Errorf("cannot create upstream cluster without discovery chain for %s", uid)
	}

	if uid.Peer != "" && forMeshGateway {
		return nil, errors.New("impossible to get a peer discovery chain in a mesh gateway")
	}

	upstreamsSnapshot, err := cfgSnap.ToConfigSnapshotUpstreams()

	// Mesh gateways are exempt: only cluster peering targets use
	// upstreamsSnapshot, and transitive failover and redirects are not
	// supported.
	if err != nil && !forMeshGateway {
		return nil, err
	}

	rawUpstreamConfig := s.parseChainUpstreamConfig(uid, upstream)
	in := &chainClustersInput{
		uid:               *uid,
		chain:             chain,
		cfgSnap:           cfgSnap,
		upstreamsSnapshot: upstreamsSnapshot,
		rawUpstreamConfig: &rawUpstreamConfig,
		forMeshGateway:    forMeshGateway,
	}
	escapeHatchCluster, err := s.chainEscapeHatchCluster(in)
	if err != nil {
		return nil, err
	}

	out, err := s.makeChainNodeClusters(in)
	if err != nil {
		return nil, err
	}
	if escapeHatchCluster == nil {
		return out, nil
	}

	if len(out) != 1 {
		return nil, errors.New("cannot inject escape hatch cluster when discovery chain had no nodes")
	}
	// Put the cluster of the user on top of the default cluster.
	escapeHatchCluster.TransportSocket = out[0].TransportSocket
	return []*envoy_cluster_v3.Cluster{escapeHatchCluster}, nil
}

// parseChainUpstreamConfig returns the upstream config without the defaults.
// The upstream can be nil.
func (s *ResourceGenerator) parseChainUpstreamConfig(uid *proxycfg.UpstreamID, upstream *structs.Upstream) structs.UpstreamConfig {
	upstreamConfigMap := make(map[string]interface{})
	if upstream != nil {
		upstreamConfigMap = upstream.Config
	}

	rawUpstreamConfig, err := structs.ParseUpstreamConfigNoDefaults(upstreamConfigMap)
	if err != nil {
		// Do not fail on a config error. Log a warning. On an error, the parse
		// function returns the default config, so it is safe to continue.
		s.Logger.Warn("failed to parse", "upstream", uid,
			"error", err)
	}
	return rawUpstreamConfig
}

// chainClustersInput holds the data that the clusters of a discovery chain
// need.
type chainClustersInput struct {
	uid               proxycfg.UpstreamID
	chain             *structs.CompiledDiscoveryChain
	cfgSnap           *proxycfg.ConfigSnapshot
	upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams
	rawUpstreamConfig *structs.UpstreamConfig
	forMeshGateway    bool
}

// chainEscapeHatchCluster returns the cluster of the envoy_cluster_json
// escape hatch of the upstream. It returns nil for a mesh gateway, when the
// upstream has no escape hatch, and when the user configured the discovery
// chain.
func (s *ResourceGenerator) chainEscapeHatchCluster(in *chainClustersInput) (*envoy_cluster_v3.Cluster, error) {
	if in.forMeshGateway || in.rawUpstreamConfig.EnvoyClusterJSON == "" {
		return nil, nil
	}
	if !in.chain.Default {
		s.Logger.Warn("ignoring escape hatch setting, because a discovery chain is configured for",
			"discovery chain", in.chain.ServiceName, "upstream", in.uid,
			"envoy_cluster_json", in.chain.ServiceName)
		return nil, nil
	}
	// The envoy_cluster_json escape hatch applies only to a default
	// discovery chain.
	return makeClusterFromUserConfig(in.rawUpstreamConfig.EnvoyClusterJSON)
}

// makeChainNodeClusters returns the clusters of the resolver nodes of the
// discovery chain.
func (s *ResourceGenerator) makeChainNodeClusters(in *chainClustersInput) ([]*envoy_cluster_v3.Cluster, error) {
	var out []*envoy_cluster_v3.Cluster
	for _, node := range in.chain.Nodes {
		switch {
		case node == nil:
			return nil, errors.New("impossible to process a nil node")
		case node.Type != structs.DiscoveryGraphNodeTypeResolver:
			continue
		case node.Resolver == nil:
			return nil, errors.New("impossible to process a non-resolver node")
		}

		nodeClusters, err := s.makeResolverNodeClusters(in, node)
		if err != nil {
			return nil, err
		}
		out = append(out, nodeClusters...)
	}
	return out, nil
}

// makeResolverNodeClusters returns the clusters of a resolver node of the
// discovery chain: an aggregate cluster for a failover, and a cluster for
// each target group.
func (s *ResourceGenerator) makeResolverNodeClusters(
	in *chainClustersInput,
	node *structs.DiscoveryGraphNode,
) ([]*envoy_cluster_v3.Cluster, error) {
	// The primary prefix prevents bugs from shadowed names.
	primaryTargetID := node.Resolver.Target
	primaryTarget := in.chain.Targets[primaryTargetID]
	primaryTargetClusterName := s.getTargetClusterName(in.upstreamsSnapshot, in.chain, primaryTargetID, in.forMeshGateway)
	if primaryTargetClusterName == "" {
		return nil, nil
	}
	upstreamConfig := finalizeUpstreamConfig(in.rawUpstreamConfig, in.chain, node.Resolver.ConnectTimeout)

	if in.forMeshGateway && !in.cfgSnap.Locality.Matches(primaryTarget.Datacenter, primaryTarget.Partition) {
		s.Logger.Warn("ignoring discovery chain target that crosses a datacenter or partition boundary in a mesh gateway",
			"target", primaryTarget,
			"gatewayLocality", in.cfgSnap.Locality,
		)
		return nil, nil
	}

	mappedTargets, err := s.mapDiscoChainTargets(in.cfgSnap, in.chain, node, upstreamConfig.Protocol, in.forMeshGateway)
	if err != nil {
		return nil, err
	}

	targetGroups, err := mappedTargets.groupedTargets()
	if err != nil {
		return nil, err
	}

	out := make([]*envoy_cluster_v3.Cluster, 0, len(targetGroups)+1)
	if mappedTargets.failover {
		var aggregate *envoy_cluster_v3.Cluster
		aggregate, err = makeFailoverAggregateCluster(mappedTargets.baseClusterName, targetGroups, node.Resolver.ConnectTimeout)
		if err != nil {
			return nil, err
		}
		out = append(out, aggregate)
	}

	for i := range targetGroups {
		var c *envoy_cluster_v3.Cluster
		c, err = s.makeTargetGroupCluster(in, node, &upstreamConfig, &targetGroups[i])
		if err != nil {
			return nil, err
		}
		if c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// makeFailoverAggregateCluster returns the aggregate cluster of a failover.
// It sends the traffic to the clusters of the target groups, in their order.
func makeFailoverAggregateCluster(
	name string,
	targetGroups []discoChainTargetGroup,
	connectTimeout time.Duration,
) (*envoy_cluster_v3.Cluster, error) {
	failoverClusterNames := make([]string, 0, len(targetGroups))
	for i := range targetGroups {
		failoverClusterNames = append(failoverClusterNames, targetGroups[i].ClusterName)
	}

	aggregateClusterConfig, err := anypb.New(&envoy_aggregate_cluster_v3.ClusterConfig{
		Clusters: failoverClusterNames,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to construct the aggregate cluster %q: %w", name, err)
	}

	return &envoy_cluster_v3.Cluster{
		Name:           name,
		AltStatName:    name,
		ConnectTimeout: durationpb.New(connectTimeout),
		LbPolicy:       envoy_cluster_v3.Cluster_CLUSTER_PROVIDED,
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_ClusterType{
			ClusterType: &envoy_cluster_v3.Cluster_CustomClusterType{
				Name:        "envoy.clusters.aggregate",
				TypedConfig: aggregateClusterConfig,
			},
		},
	}, nil
}

// makeTargetGroupCluster returns the EDS cluster of a target group. It
// returns nil when the group has no target.
func (s *ResourceGenerator) makeTargetGroupCluster(
	in *chainClustersInput,
	node *structs.DiscoveryGraphNode,
	upstreamConfig *structs.UpstreamConfig,
	group *discoChainTargetGroup,
) (*envoy_cluster_v3.Cluster, error) {
	s.Logger.Debug("generating cluster for", "cluster", group.ClusterName)
	c := &envoy_cluster_v3.Cluster{
		Name:                 group.ClusterName,
		AltStatName:          group.ClusterName,
		ConnectTimeout:       durationpb.New(node.Resolver.ConnectTimeout),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_EDS},
		CommonLbConfig:       makeNoPanicThresholdLbConfig(),
		EdsClusterConfig:     makeADSEDSClusterConfig(),
		// TODO(peering): make circuit breakers or outlier detection work?
		CircuitBreakers: &envoy_cluster_v3.CircuitBreakers{
			Thresholds: makeThresholdsIfNeeded(upstreamConfig.Limits),
		},
		OutlierDetection: ToOutlierDetection(upstreamConfig.PassiveHealthCheck, nil, true),
	}

	if err := injectLBToCluster(node.LoadBalancer, c); err != nil {
		return nil, fmt.Errorf("failed to apply load balancer configuration to cluster %q: %w", group.ClusterName, err)
	}

	if usesHTTP2(upstreamConfig.Protocol) {
		if err := s.setHTTP2ProtocolOptions(c); err != nil {
			return nil, err
		}
	}

	if len(group.Targets) == 0 {
		return nil, nil
	}
	if len(group.Targets) > 1 {
		return nil, errors.New("cannot have more than one target")
	}

	targetInfo := group.Targets[0]
	if !in.forMeshGateway {
		s.applyRemoteGatewayHostnames(in, c, targetInfo.TargetID)
	}

	if targetInfo.TLSContext != nil {
		transportSocket, err := makeUpstreamTLSTransportSocket(targetInfo.TLSContext)
		if err != nil {
			return nil, err
		}
		c.TransportSocket = transportSocket
	}
	return c, nil
}

// applyRemoteGatewayHostnames makes c a DNS cluster when the remote gateways
// of the target have host names. EDS cannot send host names.
func (s *ResourceGenerator) applyRemoteGatewayHostnames(in *chainClustersInput, c *envoy_cluster_v3.Cluster, targetID string) {
	hostnames := remoteGatewayHostnameEndpoints(
		in.chain.Targets[targetID],
		in.cfgSnap.Locality,
		in.upstreamsSnapshot.WatchedGatewayEndpoints[in.uid],
	)
	if len(hostnames) == 0 {
		return
	}
	c.EdsClusterConfig = nil
	configureClusterWithHostnames(s.Logger, c, "", hostnames, true /*isRemote*/, false /*onlyPassing*/)
}

func (s *ResourceGenerator) makeExportedUpstreamClustersForMeshGateway(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	// NOTE: The mesh gateway has one cluster for each service (and subset) in
	// the local datacenter already. But these clusters are not reliable for
	// inbound peered traffic to a discovery chain.
	//
	// First, they do not add TLS. So HTTP-like L7 protocols cannot use them.
	//
	// Also, they are thin wrappers around simple catalog resolutions. Most
	// service-resolver settings, such as the failover section, do not change
	// them.
	//
	// So this function makes new clusters only for the peered traffic that
	// comes in. They have a unique cluster name prefix, which prevents
	// collisions and keeps the two uses separate.
	var clusters []proto.Message

	// The key is the cluster name.
	createdExportedClusters := make(map[string]struct{})
	for _, svc := range cfgSnap.MeshGatewayValidExportedServices() {
		chain := cfgSnap.MeshGateway.DiscoveryChain[svc]
		uid := proxycfg.NewUpstreamIDFromServiceName(svc)

		exportClusters, err := s.makeUpstreamClustersForDiscoveryChain(
			&uid,
			nil,
			chain,
			cfgSnap,
			true,
		)
		if err != nil {
			return nil, err
		}

		for _, cluster := range exportClusters {
			if _, ok := createdExportedClusters[cluster.Name]; ok {
				continue
			}
			createdExportedClusters[cluster.Name] = struct{}{}
			clusters = append(clusters, cluster)
		}
	}

	return clusters, nil
}

// injectSANMatcher updates a TLS context so that it verifies the upstream SAN.
func injectSANMatcher(tlsContext *envoy_tls_v3.CommonTlsContext, matchStrings ...string) error {
	if tlsContext == nil {
		return errors.New("invalid type: expected CommonTlsContext_ValidationContext not to be nil")
	}

	validationCtx, ok := tlsContext.ValidationContextType.(*envoy_tls_v3.CommonTlsContext_ValidationContext)
	if !ok {
		return fmt.Errorf("invalid type: expected CommonTlsContext_ValidationContext, got %T",
			tlsContext.ValidationContextType)
	}

	matchers := make([]*envoy_matcher_v3.StringMatcher, 0, len(matchStrings))
	for _, m := range matchStrings {
		matchers = append(matchers, &envoy_matcher_v3.StringMatcher{
			MatchPattern: &envoy_matcher_v3.StringMatcher_Exact{
				Exact: m,
			},
		})
	}

	//nolint:staticcheck // SA1019: MatchTypedSubjectAltNames changes the golden files.
	validationCtx.ValidationContext.MatchSubjectAltNames = matchers

	return nil
}

// makeClusterFromUserConfig returns the cluster that the JSON string in the
// canonical proto3 form encodes. It returns an error when the string is not
// correct. Config that other systems make is usually in this form.
func makeClusterFromUserConfig(configJSON string) (*envoy_cluster_v3.Cluster, error) {
	// The string has a type field. So decode it as an anypb.Any first.
	var anyCfg anypb.Any
	if err := protojson.Unmarshal([]byte(configJSON), &anyCfg); err != nil {
		return nil, err
	}

	// Then decode the cluster from the value.
	var c envoy_cluster_v3.Cluster
	if err := proto.Unmarshal(anyCfg.Value, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// clusterOpts holds the options of a gateway cluster.
type clusterOpts struct {
	// name is the name of the cluster.
	name string

	// isRemote tells if the cluster is in a remote DC. Then the code prefers
	// a WAN address.
	isRemote bool

	// onlyPassing tells if the endpoints without the `passing` status are
	// unhealthy.
	onlyPassing bool

	// connectTimeout is the timeout of new network connections to the hosts
	// of the cluster.
	connectTimeout time.Duration

	// hostnameEndpoints is a list of endpoints with a host name as their
	// address.
	hostnameEndpoints structs.CheckServiceNodes

	// addresses are valid address and port pairs for external routes. The
	// cluster config holds these addresses. The cluster never uses EDS.
	addresses []structs.ServiceAddress
}

// makeGatewayCluster makes an Envoy cluster for a mesh or terminating gateway.
func (s *ResourceGenerator) makeGatewayCluster(snap *proxycfg.ConfigSnapshot, opts *clusterOpts) *envoy_cluster_v3.Cluster {
	cfg := s.gatewayConfig(snap)
	connectTimeout := opts.connectTimeout
	if connectTimeout <= 0 {
		connectTimeout = time.Duration(cfg.ConnectTimeoutMs) * time.Millisecond
	}

	cluster := &envoy_cluster_v3.Cluster{
		Name:           opts.name,
		ConnectTimeout: durationpb.New(connectTimeout),

		// An empty config enables outlier detection with the default config.
		OutlierDetection: &envoy_cluster_v3.OutlierDetection{},
	}

	// TCP keepalive applies to terminating gateway upstreams and to remote
	// mesh gateways.
	remoteUpstream := opts.isRemote || snap.Kind == structs.ServiceKindTerminatingGateway
	if remoteUpstream && cfg.TCPKeepaliveEnable {
		cluster.UpstreamConnectionOptions = makeTCPKeepaliveOptions(&cfg)
	}

	// No service instance has a host name. EDS supplies the endpoint IP
	// addresses.
	if len(opts.hostnameEndpoints) == 0 {
		cluster.ClusterDiscoveryType = &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_EDS}
		cluster.EdsClusterConfig = makeADSEDSClusterConfig()
		return cluster
	}
	configureClusterWithHostnames(
		s.Logger,
		cluster,
		cfg.DNSDiscoveryType,
		opts.hostnameEndpoints,
		opts.isRemote,
		opts.onlyPassing,
	)
	return cluster
}

// gatewayConfig returns the gateway config of the proxy. A parse error gives
// only a warning, because the parse function then returns the defaults.
func (s *ResourceGenerator) gatewayConfig(snap *proxycfg.ConfigSnapshot) GatewayConfig {
	cfg, err := ParseGatewayConfig(snap.Proxy.Config)
	if err != nil {
		s.Logger.Warn("failed to parse gateway config", "error", err)
	}
	return cfg
}

// makeTCPKeepaliveOptions returns the TCP keepalive options of the gateway
// config. A zero value keeps the Envoy default.
func makeTCPKeepaliveOptions(cfg *GatewayConfig) *envoy_cluster_v3.UpstreamConnectionOptions {
	keepalive := &envoy_core_v3.TcpKeepalive{}
	if cfg.TCPKeepaliveTime != 0 {
		keepalive.KeepaliveTime = makeUint32Value(cfg.TCPKeepaliveTime)
	}
	if cfg.TCPKeepaliveInterval != 0 {
		keepalive.KeepaliveInterval = makeUint32Value(cfg.TCPKeepaliveInterval)
	}
	if cfg.TCPKeepaliveProbes != 0 {
		keepalive.KeepaliveProbes = makeUint32Value(cfg.TCPKeepaliveProbes)
	}
	return &envoy_cluster_v3.UpstreamConnectionOptions{TcpKeepalive: keepalive}
}

// configureClusterWithHostnames makes the cluster a DNS cluster with one
// endpoint from hostnameEndpoints, which must not be empty. Envoy resolves
// the host name of the endpoint.
//
// isRemote tells if the cluster is in a remote DC or partition. Then the code
// prefers a WAN address. onlyPassing tells if the endpoints without the `passing`
// status are unhealthy.
func configureClusterWithHostnames(
	logger *slog.Logger,
	cluster *envoy_cluster_v3.Cluster,
	dnsDiscoveryType string,
	hostnameEndpoints structs.CheckServiceNodes,
	isRemote bool,
	onlyPassing bool,
) {
	assert.That(len(hostnameEndpoints) > 0, "a host name cluster needs at least one endpoint")

	// Envoy resolves the host name of a service instance with DNS. So use a
	// DNS cluster type, and send the host name endpoints with CDS.
	//nolint:staticcheck // SA1019: DnsResolutionConfig changes the golden files.
	cluster.DnsRefreshRate = durationpb.New(hostnameDNSRefreshRate)
	cluster.DnsLookupFamily = envoy_cluster_v3.Cluster_V4_ONLY

	discoveryType := envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_LOGICAL_DNS}
	if dnsDiscoveryType == "strict_dns" {
		discoveryType.Type = envoy_cluster_v3.Cluster_STRICT_DNS
	}
	cluster.ClusterDiscoveryType = &discoveryType

	endpoint, hostname, idx, healthy := pickHostnameEndpoint(hostnameEndpoints, isRemote, onlyPassing)
	dc := hostnameEndpoints[idx].Node.Datacenter
	service := hostnameEndpoints[idx].Service.CompoundServiceName()

	if !healthy {
		logger.Warn("upstream service does not contain any healthy instances",
			"dc", dc, "service", service.String())
	}
	if uniqueHostnameCount(hostnameEndpoints, isRemote) > 1 {
		logger.Warn("service contains instances with more than one unique hostname; Envoy resolves only one of them",
			"hostname", hostname, "dc", dc, "service", service.String())
	}

	cluster.LoadAssignment = &envoy_endpoint_v3.ClusterLoadAssignment{
		ClusterName: cluster.Name,
		Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{
			{
				LbEndpoints: []*envoy_endpoint_v3.LbEndpoint{endpoint},
			},
		},
	}
}

// pickHostnameEndpoint returns the first healthy endpoint, its host name and
// its index. When no endpoint is healthy, it returns the last endpoint as the
// fallback, with an empty host name, index 0 and healthy false.
func pickHostnameEndpoint(
	endpoints structs.CheckServiceNodes,
	isRemote, onlyPassing bool,
) (ep *envoy_endpoint_v3.LbEndpoint, hostname string, idx int, healthy bool) {
	for i, e := range endpoints {
		_, addr, port := e.BestAddress(isRemote)
		health, weight := calculateEndpointHealthAndWeight(e, onlyPassing)
		ep = makeLbEndpoint(addr, port, health, weight)
		if health != envoy_core_v3.HealthStatus_UNHEALTHY {
			return ep, addr, i, true
		}
	}
	return ep, "", 0, false
}

// uniqueHostnameCount returns the number of different addresses of the
// endpoints.
func uniqueHostnameCount(endpoints structs.CheckServiceNodes, isRemote bool) int {
	seen := make(map[string]struct{}, len(endpoints))
	for i := range endpoints {
		// semscope: allow(NASA-P10-07) only the address is necessary here.
		_, addr, _ := endpoints[i].BestAddress(isRemote)
		seen[addr] = struct{}{}
	}
	return len(seen)
}

// makeExternalIPCluster makes an Envoy cluster for routes to IP addresses
// outside of Consul. Terminating gateways use it for Destinations.
func (s *ResourceGenerator) makeExternalIPCluster(snap *proxycfg.ConfigSnapshot, opts *clusterOpts) *envoy_cluster_v3.Cluster {
	cfg := s.gatewayConfig(snap)
	connectTimeout := opts.connectTimeout
	if connectTimeout <= 0 {
		connectTimeout = time.Duration(cfg.ConnectTimeoutMs) * time.Millisecond
	}

	endpoints := make([]*envoy_endpoint_v3.LbEndpoint, 0, len(opts.addresses))
	for _, pair := range opts.addresses {
		endpoints = append(endpoints, makeEndpoint(pair.Address, pair.Port))
	}

	return &envoy_cluster_v3.Cluster{
		Name:           opts.name,
		ConnectTimeout: durationpb.New(connectTimeout),

		// An empty config enables outlier detection with the default config.
		OutlierDetection:     &envoy_cluster_v3.OutlierDetection{},
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_STATIC},
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: opts.name,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{
				{
					LbEndpoints: endpoints,
				},
			},
		},
	}
}

// makeExternalHostnameCluster makes an Envoy cluster for host name endpoints
// that DNS resolves. Terminating gateways use it for Destinations. Mesh
// gateways use it for peering control plane traffic. The connect timeout
// always comes from the gateway config.
func (s *ResourceGenerator) makeExternalHostnameCluster(
	snap *proxycfg.ConfigSnapshot,
	opts *clusterOpts,
	discoveryType envoy_cluster_v3.Cluster_DiscoveryType,
) *envoy_cluster_v3.Cluster {
	cfg := s.gatewayConfig(snap)

	endpoints := make([]*envoy_endpoint_v3.LbEndpoint, 0, len(opts.addresses))
	for _, pair := range opts.addresses {
		endpoints = append(endpoints, &envoy_endpoint_v3.LbEndpoint{
			HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
				Endpoint: &envoy_endpoint_v3.Endpoint{
					Address: makeAddress(pair.Address, pair.Port),
				},
			},
		})
	}

	cluster := &envoy_cluster_v3.Cluster{
		Name:           opts.name,
		ConnectTimeout: durationpb.New(time.Duration(cfg.ConnectTimeoutMs) * time.Millisecond),

		// An empty config enables outlier detection with the default config.
		OutlierDetection:     &envoy_cluster_v3.OutlierDetection{},
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: discoveryType},
		DnsLookupFamily:      envoy_cluster_v3.Cluster_V4_ONLY,
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: opts.name,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{{
				LbEndpoints: endpoints,
			}},
		},
	}
	//nolint:staticcheck // SA1019: DnsResolutionConfig changes the golden files.
	cluster.DnsRefreshRate = durationpb.New(hostnameDNSRefreshRate)
	return cluster
}

func makeThresholdsIfNeeded(limits *structs.UpstreamLimits) []*envoy_cluster_v3.CircuitBreakers_Thresholds {
	if limits == nil {
		return nil
	}

	threshold := &envoy_cluster_v3.CircuitBreakers_Thresholds{}

	// Do not set a threshold for a nil value. Then Envoy uses its default.
	if limits.MaxConnections != nil {
		threshold.MaxConnections = makeUint32Value(*limits.MaxConnections)
	}
	if limits.MaxPendingRequests != nil {
		threshold.MaxPendingRequests = makeUint32Value(*limits.MaxPendingRequests)
	}
	if limits.MaxConcurrentRequests != nil {
		threshold.MaxRequests = makeUint32Value(*limits.MaxConcurrentRequests)
	}

	return []*envoy_cluster_v3.CircuitBreakers_Thresholds{threshold}
}

func makeLbEndpoint(addr string, port int, health envoy_core_v3.HealthStatus, weight int) *envoy_endpoint_v3.LbEndpoint {
	return &envoy_endpoint_v3.LbEndpoint{
		HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{
			Endpoint: &envoy_endpoint_v3.Endpoint{
				Address: makeAddress(addr, port),
			},
		},
		HealthStatus:        health,
		LoadBalancingWeight: makeUint32Value(weight),
	}
}

func injectLBToCluster(ec *structs.LoadBalancer, c *envoy_cluster_v3.Cluster) error {
	if ec == nil {
		return nil
	}

	switch ec.Policy {
	case "":
		return nil
	case structs.LBPolicyLeastRequest:
		c.LbPolicy = envoy_cluster_v3.Cluster_LEAST_REQUEST

		if ec.LeastRequestConfig != nil {
			c.LbConfig = &envoy_cluster_v3.Cluster_LeastRequestLbConfig_{
				LeastRequestLbConfig: &envoy_cluster_v3.Cluster_LeastRequestLbConfig{
					ChoiceCount: &wrapperspb.UInt32Value{Value: ec.LeastRequestConfig.ChoiceCount},
				},
			}
		}
	case structs.LBPolicyRoundRobin:
		c.LbPolicy = envoy_cluster_v3.Cluster_ROUND_ROBIN

	case structs.LBPolicyRandom:
		c.LbPolicy = envoy_cluster_v3.Cluster_RANDOM

	case structs.LBPolicyRingHash:
		c.LbPolicy = envoy_cluster_v3.Cluster_RING_HASH

		if ec.RingHashConfig != nil {
			c.LbConfig = &envoy_cluster_v3.Cluster_RingHashLbConfig_{
				RingHashLbConfig: &envoy_cluster_v3.Cluster_RingHashLbConfig{
					MinimumRingSize: &wrapperspb.UInt64Value{Value: ec.RingHashConfig.MinimumRingSize},
					MaximumRingSize: &wrapperspb.UInt64Value{Value: ec.RingHashConfig.MaximumRingSize},
				},
			}
		}
	case structs.LBPolicyMaglev:
		c.LbPolicy = envoy_cluster_v3.Cluster_MAGLEV

	default:
		return fmt.Errorf("unsupported load balancer policy %q for cluster %q", ec.Policy, c.Name)
	}
	return nil
}

func (s *ResourceGenerator) setHTTP2ProtocolOptions(c *envoy_cluster_v3.Cluster) error {
	cfg := &envoy_upstreams_v3.HttpProtocolOptions{
		UpstreamProtocolOptions: &envoy_upstreams_v3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &envoy_upstreams_v3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &envoy_upstreams_v3.HttpProtocolOptions_ExplicitHttpConfig_Http2ProtocolOptions{
					Http2ProtocolOptions: &envoy_core_v3.Http2ProtocolOptions{},
				},
			},
		},
	}
	typedCfg, err := anypb.New(cfg)
	if err != nil {
		return err
	}
	c.TypedExtensionProtocolOptions = map[string]*anypb.Any{
		"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": typedCfg,
	}

	return nil
}

// generatePeeredClusterName returns an SNI-like cluster name which mimics PeeredServiceSNI
// but excludes partition information which could be ambiguous (local vs remote partition).
func generatePeeredClusterName(uid *proxycfg.UpstreamID, tb *pbpeering.PeeringTrustBundle) string {
	return strings.Join([]string{
		uid.Name,
		uid.NamespaceOrDefault(),
		uid.Peer,
		"external",
		tb.TrustDomain,
	}, ".")
}

func (s *ResourceGenerator) getTargetClusterName(upstreamsSnapshot *proxycfg.ConfigSnapshotUpstreams, chain *structs.CompiledDiscoveryChain, tid string, forMeshGateway bool) string {
	target := chain.Targets[tid]
	clusterName := target.Name
	targetUID := proxycfg.NewUpstreamIDFromTargetID(tid)
	if targetUID.Peer != "" {
		tbs, ok := upstreamsSnapshot.UpstreamPeerTrustBundles.Get(targetUID.Peer)
		// A cluster on a peer needs the trust bundle. The trust bundle is
		// usually ready soon.
		if !ok {
			s.Logger.Debug("peer trust bundle not ready for discovery chain target",
				"peer", targetUID.Peer,
				"target", tid,
			)
			return ""
		}

		clusterName = generatePeeredClusterName(&targetUID, tbs)
	}
	clusterName = CustomizeClusterName(clusterName, chain)
	if forMeshGateway {
		clusterName = meshGatewayExportedClusterNamePrefix + clusterName
	}
	return clusterName
}
