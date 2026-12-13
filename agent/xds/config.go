// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"strings"

	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/go-viper/mapstructure/v2"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/decode"
)

// protocolTCP is the default protocol of a service.
const protocolTCP = "tcp"

// ProxyConfig has the keys of Connect.Proxy.Config that we know. Note:
// it has only the config keys that change the runtime config that xDS
// sends. For the Envoy config keys of the bootstrap config, see
// command/connect/envoy/bootstrap_config.go.
type ProxyConfig struct {
	// PublicListenerJSON fully replaces ("escape hatch") the public listener
	// of the upstream. The code adds the Connect server TLS certificate and
	// validation context, and they replace the TLS settings of the JSON. The code
	// also puts an AuthZ filter first in each filterChain, to enforce the
	// access control of Connect.
	//
	// Note: This escape hatch works with the discovery chain.
	PublicListenerJSON string `mapstructure:"envoy_public_listener_json"`

	// ListenerTracingJSON fully replaces ("escape hatch") the tracing
	// configuration of the listeners.
	//
	// Note: This escape hatch works with the discovery chain.
	ListenerTracingJSON string `mapstructure:"envoy_listener_tracing_json"`

	// LocalClusterJSON is a complete override ("escape hatch") for the
	// local application cluster.
	//
	// Note: This escape hatch is compatible with the discovery chain.
	LocalClusterJSON string `mapstructure:"envoy_local_cluster_json"`

	// LocalConnectTimeoutMs is the time limit in milliseconds to make a new
	// connection to the local app instance. The default is 5000 (5 seconds).
	LocalConnectTimeoutMs int `mapstructure:"local_connect_timeout_ms"`

	// LocalRequestTimeoutMs is the time limit in milliseconds of the HTTP requests
	// to the local app instance. If it is not set, the code sets no value, and the
	// Envoy default applies (15s)
	LocalRequestTimeoutMs *int `mapstructure:"local_request_timeout_ms"`

	// LocalIdleTimeoutMs is the idle time limit in milliseconds of the HTTP streams
	// to the local app instance. If it is not set, the code sets no value, and the
	// Envoy default applies (300s)
	LocalIdleTimeoutMs *int `mapstructure:"local_idle_timeout_ms"`

	// Protocol is the protocol of the service. The valid values are "tcp",
	// "http" and "grpc". The code uses tcp for all other values. The protocol
	// enables features such as metrics for each request, connection
	// pools, tracing and routing.
	Protocol string `mapstructure:"protocol"`

	// BindAddress overrides the address the proxy's listener binds to. This
	// enables proxies in network namespaces to bind to a different address
	// than the host address.
	BindAddress string `mapstructure:"bind_address"`

	// BindPort replaces the port of the listener of the proxy. Then
	// a proxy in a network namespace can bind to a port that is not
	// the advertised host port.
	BindPort int `mapstructure:"bind_port"`

	// MaxInboundConnections is the maximum number of inbound connections to
	// the proxy. If not set, the default is 0 (no limit).
	MaxInboundConnections int `mapstructure:"max_inbound_connections"`

	// BalanceInboundConnections tells how the proxy divides the
	// connections between worker threads. Only envoy proxies use it.
	BalanceInboundConnections string `json:",omitempty" alias:"balance_inbound_connections"`
}

// ParseProxyConfig returns the ProxyConfig of an opaque map. If the parse
// fails, it returns the error and the default config. Then the caller can
// select if and how to report the error.
func ParseProxyConfig(m map[string]interface{}) (ProxyConfig, error) {
	var cfg ProxyConfig
	decodeConf := &mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			decode.HookTranslateKeys,
		),
		Result:           &cfg,
		WeaklyTypedInput: true,
	}
	decoder, err := mapstructure.NewDecoder(decodeConf)
	if err != nil {
		return cfg, err
	}
	err = decoder.Decode(m)
	if err != nil {
		return cfg, err
	}

	// Set the defaults (also when it returns an error)
	if cfg.Protocol == "" {
		cfg.Protocol = protocolTCP
	} else {
		cfg.Protocol = strings.ToLower(cfg.Protocol)
	}
	if cfg.LocalConnectTimeoutMs < 1 {
		cfg.LocalConnectTimeoutMs = 5000
	}

	return cfg, err
}

// GatewayConfig has the keys of the gateway proxy config that the xDS
// server reads.
type GatewayConfig struct {
	// BindTaggedAddresses, when set, adds a listener for each tagged address
	// of the service, and also for the main service address. Use it only when
	// the tagged addresses are IP addresses of network interfaces that Envoy can
	// see. Do not use it for DNS names. Do not use it when an external entity
	// maps the IP to Envoy (for example, AWS EC2 maps a public IP to the private
	// interface). For these cases, see the BindAddresses config
	BindTaggedAddresses bool `mapstructure:"envoy_gateway_bind_tagged_addresses" alias:"envoy_mesh_gateway_bind_tagged_addresses"`

	// BindAddresses additional bind addresses to configure listeners for
	BindAddresses map[string]structs.ServiceAddress `mapstructure:"envoy_gateway_bind_addresses" alias:"envoy_mesh_gateway_bind_addresses"`

	// NoDefaultBind tells that we must not bind to the default address of the
	// gateway service
	NoDefaultBind bool `mapstructure:"envoy_gateway_no_default_bind" alias:"envoy_mesh_gateway_no_default_bind"`

	// DNSDiscoveryType indicates the DNS service discovery type.
	// See: https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/service_discovery#arch-overview-service-discovery-types
	DNSDiscoveryType string `mapstructure:"envoy_dns_discovery_type"`

	// ConnectTimeoutMs is the time limit in milliseconds to make a new
	// connection to this upstream. The default is 5000 (5 seconds).
	ConnectTimeoutMs int `mapstructure:"connect_timeout_ms"`

	// TCP keepalive settings for remote gateway upstreams (mesh gateways and terminating gateway upstreams).
	// See: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/address.proto#envoy-v3-api-msg-config-core-v3-tcpkeepalive
	TCPKeepaliveEnable   bool `mapstructure:"envoy_gateway_remote_tcp_enable_keepalive"`
	TCPKeepaliveTime     int  `mapstructure:"envoy_gateway_remote_tcp_keepalive_time"`
	TCPKeepaliveInterval int  `mapstructure:"envoy_gateway_remote_tcp_keepalive_interval"`
	TCPKeepaliveProbes   int  `mapstructure:"envoy_gateway_remote_tcp_keepalive_probes"`
}

// ParseGatewayConfig returns the GatewayConfig of an opaque map. If the parse
// fails, it returns the error and the default config. Then the caller can
// select if and how to report the error
func ParseGatewayConfig(m map[string]interface{}) (GatewayConfig, error) {
	var cfg GatewayConfig
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			decode.HookTranslateKeys,
		),
		Result:           &cfg,
		WeaklyTypedInput: true,
	})
	if err != nil {
		return cfg, err
	}
	err = d.Decode(m)
	if err != nil {
		return cfg, err
	}

	if cfg.ConnectTimeoutMs < 1 {
		cfg.ConnectTimeoutMs = 5000
	}

	cfg.DNSDiscoveryType = strings.ToLower(cfg.DNSDiscoveryType)

	return cfg, err
}

// ToOutlierDetection returns an envoy.OutlierDetection with the values of structs.PassiveHealthCheck.
// If all values are zero, return an empty OutlierDetection. Then outlier
// detection uses the default values.
//   - If override is not nil, its values replace the values of p (for example, ingress gateway defaults)
//   - allowZero is for the legacy case where connect-proxy and mesh gateway can set 0
//     for EnforcingConsecutive5xx. The proto of PassiveHealthCheck requires that the
//     EnforcingConsecutive5xx of an ingress gateway is > 0.
func ToOutlierDetection(p, override *structs.PassiveHealthCheck, allowZero bool) *envoy_cluster_v3.OutlierDetection {
	od := &envoy_cluster_v3.OutlierDetection{}
	applyPassiveHealthCheck(od, p, allowZero)
	// replace the default outlier detection value
	applyPassiveHealthCheck(od, override, allowZero)
	return od
}

// applyPassiveHealthCheck copies each value of p that is not zero to od. A
// nil p changes nothing.
func applyPassiveHealthCheck(od *envoy_cluster_v3.OutlierDetection, p *structs.PassiveHealthCheck, allowZero bool) {
	if p == nil {
		return
	}
	if p.Interval != 0 {
		od.Interval = durationpb.New(p.Interval)
	}
	if p.MaxFailures != 0 {
		od.Consecutive_5Xx = &wrapperspb.UInt32Value{Value: p.MaxFailures}
	}
	// NOTE: EnforcingConsecutive5xx must be greater than 0 for ingress-gateway
	if p.EnforcingConsecutive5xx != nil && (*p.EnforcingConsecutive5xx != 0 || allowZero) {
		od.EnforcingConsecutive_5Xx = &wrapperspb.UInt32Value{Value: *p.EnforcingConsecutive5xx}
	}
	if p.MaxEjectionPercent != nil {
		od.MaxEjectionPercent = &wrapperspb.UInt32Value{Value: *p.MaxEjectionPercent}
	}
	if p.BaseEjectionTime != nil {
		od.BaseEjectionTime = durationpb.New(*p.BaseEjectionTime)
	}
}
