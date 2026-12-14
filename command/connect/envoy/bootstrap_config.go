// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // G505: the hash makes a short socket file name only. It is not for security.
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"strings"
	"text/template"

	"github.com/infrashift/openmiso/api"
)

const (
	selfAdminName = "self_admin"
)

// BootstrapConfig is the set of keys in a Connect.Proxy.Config map that this
// package uses. It holds only the keys that change the Envoy bootstrap. For
// the Envoy keys that change the xDS behavior at runtime, refer to
// agent/xds/config.go.
type BootstrapConfig struct {
	// StatsdURL is a simple configuration of the statsd metrics sink. For
	// tags, use DogstatsdURL. The URL must have one of these forms:
	//   - udp://<ip>:<port>
	//   - $ENV_VAR_NAME        the value of this environment variable must be
	//                          a URL in one of the forms above.
	StatsdURL string `mapstructure:"envoy_statsd_url"`

	// DogstatsdURL is a simple configuration of the dogstatsd metrics sink.
	// This sink accepts tags and Unix domain sockets. The URL must have one of
	// these forms:
	//   - udp://<ip>:<port>
	//   - unix:///full/path/to/unix.sock
	//   - $ENV_VAR_NAME        the value of this environment variable must be
	//                          a URL in one of the forms above.
	DogstatsdURL string `mapstructure:"envoy_dogstatsd_url"`

	// StatsTags is a list of tags that Envoy adds to the metrics. They go into
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/metrics/v2/stats.proto#envoy-api-msg-config-metrics-v2-statsconfig
	// together with the basic tags that the command adds, for example the
	// local_cluster name. Only exact values are possible here. For a full
	// configuration of stats_config.stats_tags, set envoy_stats_config_json.
	StatsTags []string `mapstructure:"envoy_stats_tags"`

	// TelemetryCollectorBindSocketDir is the directory of a Unix socket. Envoy
	// sends its metrics to this socket. The telemetry collector gets the
	// metrics from there.
	TelemetryCollectorBindSocketDir string `mapstructure:"envoy_telemetry_collector_bind_socket_dir"`

	// PrometheusBindAddr is an <ip>:<port> where Envoy listens. The listener
	// has one /metrics HTTP endpoint for Prometheus. Envoy sends the requests
	// to the prometheus endpoint of its internal admin server. So the
	// metrics are on the network, but the full admin server API is not. Each
	// other URL gets a 404 response.
	//
	// Note: Envoy 1.9.0 has a built-in Prometheus endpoint, but it gives only
	// counters and gauges. It gives no histograms. Envoy
	// 1.10 has a fix for this.
	PrometheusBindAddr string `mapstructure:"envoy_prometheus_bind_addr"`

	// StatsBindAddr is an <ip>:<port> where Envoy listens. The listener has
	// the /stats HTTP path prefix for all agents. Envoy sends the requests to
	// the internal admin server. So the metrics are on the network, but the
	// full admin server API is not. Each other URL gets a 404 response.
	StatsBindAddr string `mapstructure:"envoy_stats_bind_addr"`

	// ReadyBindAddr is an <ip>:<port> where Envoy listens. The listener has
	// one /ready HTTP endpoint. Use it to examine the liveness of Envoy when
	// there is possibly no other listener. An ingress gateway is an example.
	//
	// Note: the service definition config map cannot set this value.
	ReadyBindAddr string `mapstructure:"-"`

	// OverrideJSONTpl replaces the base template of the bootstrap. This
	// "escape hatch" gives full control of the proxy configuration. But it is
	// difficult to keep correct, because Connect needs some parts of the
	// configuration. Use it only when necessary. Start from the default
	// template in bootstrap_tpl.go of the same version of OpenMiso and Envoy.
	OverrideJSONTpl string `mapstructure:"envoy_bootstrap_json_tpl"`

	// StaticClustersJSON is a JSON string with zero or more Cluster
	// definitions. The command appends them to the
	// "static_resources.clusters" list. Give one cluster as a plain object.
	// Put a comma between two or more clusters, as in a JSON array.
	//
	// Note: the cluster names must be unique. xDS uses the service names as
	// cluster names, because this makes the metrics simpler. So use a
	// cluster name that is not also a service name.
	//
	// Use this field, for example, for the clusters of trace or metrics
	// services.
	//
	// Refer to https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/api/v2/cds.proto.
	StaticClustersJSON string `mapstructure:"envoy_extra_static_clusters_json"`

	// StaticListenersJSON is a JSON string with zero or more Listener
	// definitions. The command appends them to the
	// "static_resources.listeners" list. Give one listener as a plain object.
	// Put a comma between two or more listeners, as in a JSON array.
	//
	// Refer to https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/api/v2/lds.proto.
	StaticListenersJSON string `mapstructure:"envoy_extra_static_listeners_json"`

	// StatsSinksJSON is a JSON string with zero or more StatsSink
	// definitions. The command appends them to the `stats_sinks` array at the
	// top level of the bootstrap config. Give one sink as a plain object. Put
	// a comma between two or more sinks, as in a JSON array.
	//
	// Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/metrics/v2/stats.proto#config-metrics-v2-statssink.
	//
	// The sinks of this field come after the sinks of StatsdURL and
	// DogstatsdURL.
	StatsSinksJSON string `mapstructure:"envoy_extra_stats_sinks_json"`

	// StatsConfigJSON is a JSON object. It is the body of the `stats_config`
	// field at the top level of the bootstrap config. Its format can change
	// with the Envoy version. Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/metrics/v2/stats.proto#envoy-api-msg-config-metrics-v2-statsconfig.
	//
	// When this field is not empty, the command ignores StatsTags.
	StatsConfigJSON string `mapstructure:"envoy_stats_config_json"`

	// StatsFlushInterval is the time between two flushes of the Envoy stats.
	// It has the proto3 "duration" string format, for example "1.12s". Refer
	// to https://developers.google.com/protocol-buffers/docs/proto3#json and
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/bootstrap/v2/bootstrap.proto#bootstrap
	StatsFlushInterval string `mapstructure:"envoy_stats_flush_interval"`

	// TracingConfigJSON is a JSON object. It is the body of the `tracing`
	// field at the top level of the bootstrap config. Its format can change
	// with the Envoy version. Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/trace/v2/trace.proto.
	TracingConfigJSON string `mapstructure:"envoy_tracing_json"`
}

// Template returns the bootstrap template to use as a base.
func (c *BootstrapConfig) Template() string {
	if c.OverrideJSONTpl != "" {
		return c.OverrideJSONTpl
	}
	return bootstrapTemplate
}

// GenerateJSON returns the indented JSON bootstrap of Envoy. It sets args
// from the BootstrapConfig, then runs the template on args.
func (c *BootstrapConfig) GenerateJSON(args *BootstrapTplArgs, omitDeprecatedTags bool) ([]byte, error) {
	if err := c.ConfigureArgs(args, omitDeprecatedTags); err != nil {
		return nil, err
	}
	t, err := template.New("bootstrap").Parse(c.Template())
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = t.Execute(&buf, args)
	if err != nil {
		return nil, err
	}

	// Indent the JSON.
	var buf2 bytes.Buffer
	if err := json.Indent(&buf2, buf.Bytes(), "", "  "); err != nil {
		return nil, err
	}

	return buf2.Bytes(), nil
}

// ConfigureArgs changes the basic template arguments with the values of the
// BootstrapConfig. The command makes the basic arguments from its flags and
// the environment.
func (c *BootstrapConfig) ConfigureArgs(args *BootstrapTplArgs, omitDeprecatedTags bool) error {
	// Set the sinks from the simple config fields. The function changes args.
	if err := c.generateStatsSinks(args); err != nil {
		return err
	}

	if c.StatsConfigJSON != "" {
		// The user sets the full StatsConfig.
		args.StatsConfigJSON = c.StatsConfigJSON
	} else {
		// Set the tags from the simple config fields.
		stats, err := generateStatsTags(args, c.StatsTags, omitDeprecatedTags)
		if err != nil {
			return err
		}
		args.StatsConfigJSON = formatStatsTags(stats)
	}

	if c.StaticClustersJSON != "" {
		args.StaticClustersJSON = c.StaticClustersJSON
	}
	if c.StaticListenersJSON != "" {
		args.StaticListenersJSON = c.StaticListenersJSON
	}
	// The listeners MUST come after the Static*JSON values above.
	if err := c.configureListeners(args); err != nil {
		return err
	}

	if c.TracingConfigJSON != "" {
		args.TracingConfigJSON = c.TracingConfigJSON
	}

	if c.StatsFlushInterval != "" {
		args.StatsFlushInterval = c.StatsFlushInterval
	}

	// The telemetry collector MUST come after the Static*JSON values above.
	if c.TelemetryCollectorBindSocketDir != "" {
		appendTelemetryCollectorConfig(args, c.TelemetryCollectorBindSocketDir)
	}

	return nil
}

// configureListeners adds the Prometheus, /stats and /ready listeners that
// the BootstrapConfig sets.
func (c *BootstrapConfig) configureListeners(args *BootstrapTplArgs) error {
	if c.PrometheusBindAddr != "" {
		if err := c.generateListenerConfig(args, c.PrometheusBindAddr, "envoy_prometheus_metrics", "path", args.PrometheusScrapePath, "/stats/prometheus", args.PrometheusBackendPort, true); err != nil {
			return err
		}
	}
	if c.StatsBindAddr != "" {
		if err := c.generateListenerConfig(args, c.StatsBindAddr, "envoy_metrics", "prefix", "/stats", "/stats", "", false); err != nil {
			return err
		}
	}
	if c.ReadyBindAddr != "" {
		if err := c.generateListenerConfig(args, c.ReadyBindAddr, "envoy_ready", "path", "/ready", "/ready", "", false); err != nil {
			return err
		}
	}
	return nil
}

func (c *BootstrapConfig) generateStatsSinks(args *BootstrapTplArgs) error {
	var statsSinks []string

	if c.StatsdURL != "" {
		sinkJSON, err := c.generateStatsSinkJSON(
			"envoy.stat_sinks.statsd",
			"type.googleapis.com/envoy.config.metrics.v3.StatsdSink",
			c.StatsdURL,
		)
		if err != nil {
			return err
		}
		statsSinks = append(statsSinks, sinkJSON)
	}
	if c.DogstatsdURL != "" {
		sinkJSON, err := c.generateStatsSinkJSON(
			"envoy.stat_sinks.dog_statsd",
			"type.googleapis.com/envoy.config.metrics.v3.DogStatsdSink",
			c.DogstatsdURL,
		)
		if err != nil {
			return err
		}
		statsSinks = append(statsSinks, sinkJSON)
	}
	if c.StatsSinksJSON != "" {
		statsSinks = append(statsSinks, c.StatsSinksJSON)
	}

	if len(statsSinks) > 0 {
		args.StatsSinksJSON = strings.Join(statsSinks, ",\n")
	}
	return nil
}

func (c *BootstrapConfig) generateStatsSinkJSON(name, typeName, addr string) (string, error) {
	// Replace the environment variable in the address.
	if len(addr) > 2 && addr[0] == '$' {
		addr = os.Getenv(addr[1:])
	} else {
		addr = os.Expand(addr, statsSinkEnvMapping)
	}

	u, err := url.Parse(addr)
	if err != nil {
		return "", fmt.Errorf("failed to parse %s sink address %q", name, addr)
	}

	var addrJSON string
	switch u.Scheme {
	case "udp":
		addrJSON = `
		"socket_address": {
			"address": "` + u.Hostname() + `",
			"port_value": ` + u.Port() + `
		}
		`
	case "unix":
		addrJSON = `
		"pipe": {
			"path": "` + u.Path + `"
		}
		`
	default:
		return "", fmt.Errorf("unsupported address protocol %q for %s sink",
			u.Scheme, name)
	}

	return `{
		"name": "` + name + `",
		"typedConfig": {
			"@type": "` + typeName + `",
			"address": {
				` + addrJSON + `
			}
		}
	}`, nil
}

func statsSinkEnvMapping(s string) string {
	allowedStatsSinkEnvVars := map[string]bool{
		"HOST_IP": true,
	}

	if !allowedStatsSinkEnvVars[s] {
		// Keep the reference when the environment variable is not on the
		// allow list.
		return fmt.Sprintf("${%s}", s)
	}
	return os.Getenv(s)
}

// tagSegment is the pattern of one segment of a metric name.
const tagSegment = `[^.]+`

// tagRule returns a rule for a stats tag. Each `%s` in pattern becomes
// tagSegment.
func tagRule(name, pattern string) []string {
	return []string{name, strings.ReplaceAll(pattern, "%s", tagSegment)}
}

// resourceTagSpecifiers returns the patterns that make tags from the metric
// names of clusters and filters.
func resourceTagSpecifiers(omitDeprecatedTags bool) ([]string, error) {
	// For all rules:
	//   - The command removes the outer capture group from the final metric name.
	//   - The inner capture group becomes the label.
	rules := clusterTagRules()
	rules = append(rules, upstreamTagRules()...)

	// The deprecated tags are from Consul 1.9.0. They stay on by default for
	// backward compatibility.
	if !omitDeprecatedTags {
		rules = append(rules, deprecatedTagRules()...)
	}

	tags := make([]string, 0, len(rules))
	for _, rule := range rules {
		m := map[string]string{
			"tag_name": rule[0],
			"regex":    rule[1],
		}
		d, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		tags = append(tags, string(d))
	}
	return tags, nil
}

// clusterTagRules returns the tag rules for the cluster metrics. The
// cluster metrics have the prefix consul.destination.
//
// The format of a cluster metric name:
// <subset>.<service>.<namespace>.<partition>.<datacenter|peering>.<internal|internal-<version>|external>.<trustdomain>.consul
//
// Examples:
// (default partition)
// - cluster.pong.default.dc2.internal.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.f8f8f8f8~pong.default.dc2.internal.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.v2.pong.default.dc2.internal.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.f8f8f8f8~v2.pong.default.dc2.internal.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.passthrough~pong.default.dc2.internal.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// (non-default partition)
// - cluster.pong.default.partA.dc2.internal-v1.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.f8f8f8f8~pong.default.partA.dc2.internal-v1.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.v2.pong.default.partA.dc2.internal-v1.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.f8f8f8f8~v2.pong.default.partA.dc2.internal-v1.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// - cluster.passthrough~pong.default.partA.dc2.internal-v1.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
// (peered)
// - cluster.pong.default.cloudpeer.external.e5b08d03-bfc3-c870-1833-baddb116e648.consul.bind_errors: 0
func clusterTagRules() [][]string {
	return [][]string{
		tagRule("miso.destination.custom_hash",
			`^cluster\.(?:passthrough~)?((?:(%s)~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.destination.service_subset",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:(%s)\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.destination.service",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?(%s)\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.destination.namespace",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?%s\.(%s)\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.destination.partition",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?%s\.%s\.(?:(%s)\.)?%s\.internal[^.]*\.%s\.miso\.)`),
		tagRule("miso.destination.datacenter",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?(%s)\.internal[^.]*\.%s\.miso\.)`),
		tagRule("miso.destination.peer",
			`^cluster\.(%s\.(?:%s\.)?(%s)\.external\.%s\.miso\.)`),
		tagRule("miso.destination.routing_type",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.(%s)\.%s\.miso\.)`),
		tagRule("miso.destination.trust_domain",
			`^cluster\.(?:passthrough~)?((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.(%s)\.miso\.)`),
		tagRule("miso.destination.target",
			`^cluster\.(?:passthrough~)?(((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s)\.%s\.%s\.miso\.)`),
		tagRule("miso.destination.full_target",
			`^cluster\.(?:passthrough~)?(((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s)\.miso\.)`),
	}
}

// upstreamTagRules returns the tag rules for the upstream listener metrics.
// These metrics have the prefix consul.upstream.
//
// The format of a listener metric name:
// <tcp|http>.upstream.<service>.<namespace>.<partition>.<datacenter>
//
// Examples:
// - tcp.upstream.db.dc1.downstream_cx_total: 0
// - http.upstream.web.frontend.west.dc1.downstream_cx_total: 0
//
// The format of a peered listener metric name:
// <tcp|http>.upstream_peered.<service>.<namespace>.peer
//
// Examples:
// - http.upstream_peered.web.frontend.cloudpeer.downstream_cx_total: 0
func upstreamTagRules() [][]string {
	return [][]string{
		tagRule("miso.upstream.service",
			`^(?:tcp|http)\.upstream(?:_peered)?\.((%s)(?:\.%s)?(?:\.%s)?\.%s\.)`),
		tagRule("miso.upstream.datacenter",
			`^(?:tcp|http)\.upstream\.(%s(?:\.%s)?(?:\.%s)?\.(%s)\.)`),
		tagRule("miso.upstream.peer",
			`^(?:tcp|http)\.upstream_peered\.(%s(?:\.%s)?\.(%s)\.)`),
		tagRule("miso.upstream.namespace",
			`^(?:tcp|http)\.upstream(?:_peered)?\.(%s(?:\.(%s))?(?:\.%s)?\.%s\.)`),
		tagRule("miso.upstream.partition",
			`^(?:tcp|http)\.upstream\.(%s(?:\.%s)?(?:\.(%s))?\.%s\.)`),
	}
}

// deprecatedTagRules returns the tag rules that Consul 1.9.0 deprecated.
func deprecatedTagRules() [][]string {
	return [][]string{
		tagRule("miso.custom_hash",
			`^cluster\.((?:(%s)~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.service_subset",
			`^cluster\.((?:%s~)?(?:(%s)\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.service",
			`^cluster\.((?:%s~)?(?:%s\.)?(%s)\.%s\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.namespace",
			`^cluster\.((?:%s~)?(?:%s\.)?%s\.(%s)\.(?:%s\.)?%s\.%s\.%s\.miso\.)`),
		tagRule("miso.datacenter",
			`^cluster\.((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?(%s)\.internal[^.]*\.%s\.miso\.)`),
		tagRule("miso.routing_type",
			`^cluster\.((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.(%s)\.%s\.miso\.)`),
		tagRule("miso.trust_domain",
			`^cluster\.((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.(%s)\.miso\.)`),
		tagRule("miso.target",
			`^cluster\.(((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s)\.%s\.%s\.miso\.)`),
		tagRule("miso.full_target",
			`^cluster\.(((?:%s~)?(?:%s\.)?%s\.%s\.(?:%s\.)?%s\.%s\.%s)\.miso\.)`),
	}
}

func formatStatsTags(tags []string) string {
	var output string
	if len(tags) > 0 {
		// The default of use_all_default_tags is true. The command sets it
		// explicitly.
		output = `{
			"stats_tags": [
				` + strings.Join(tags, ",\n") + `
			],
			"use_all_default_tags": true
		}`
	}
	return output
}

// fixedTagJSON returns the JSON of a stats tag with a fixed value.
func fixedTagJSON(name, value string) string {
	return `{
			"tag_name": "` + name + `",
			"fixed_value": "` + value + `"
		}`
}

func generateStatsTags(args *BootstrapTplArgs, initialTags []string, omitDeprecatedTags bool) ([]string, error) {
	var (
		// The names of the tags that the user sets. The defaults do not
		// replace them.
		tagNames = make(map[string]struct{})
		tagJSONs []string
	)

	for _, tag := range initialTags {
		parts := strings.SplitN(tag, "=", 2)
		// A tag with no equals sign is a boolean tag with the value 1. For
		// example, "canary" gives the tag "canary: 1".
		v := "1"
		if len(parts) == 2 {
			v = parts[1]
		}
		k := strings.ToLower(parts[0])
		tagJSONs = append(tagJSONs, fixedTagJSON(k, v))
		tagNames[k] = struct{}{}
	}

	// Add the tags for the listener and cluster parts.
	tags, err := resourceTagSpecifiers(omitDeprecatedTags)
	if err != nil {
		return nil, fmt.Errorf("failed to generate resource-specific envoy tags: %w", err)
	}
	tagJSONs = append(tagJSONs, tags...)

	for _, kv := range defaultStatsTags(args) {
		if kv.val == "" {
			// There is no data for this tag.
			continue
		}
		if _, ok := tagNames[kv.name]; ok {
			// The user sets this tag.
			continue
		}
		tagJSONs = append(tagJSONs, fixedTagJSON(kv.name, kv.val))
	}
	return tagJSONs, nil
}

// statsTag is the name and the fixed value of a stats tag.
type statsTag struct {
	name string
	val  string
}

// defaultStatsTags returns the default tags. The result is a slice, not a
// map, because the order must be the same each time.
func defaultStatsTags(args *BootstrapTplArgs) []statsTag {
	// The cluster SNI also uses "default" for an empty namespace and
	// partition.
	ns := args.Namespace
	if ns == "" {
		ns = api.IntentionDefaultNamespace
	}

	ap := args.Partition
	if ap == "" {
		ap = api.IntentionDefaultNamespace
	}

	return []statsTag{
		// The local_cluster tag is for backward compatibility. The name
		// matches some Envoy metrics examples in the docs. But it is not
		// clear for metrics dashboards.
		{name: "local_cluster", val: args.ProxyCluster},
		{name: "miso.source.service", val: args.ProxySourceService},
		{name: "miso.source.namespace", val: ns},
		{name: "miso.source.partition", val: ap},
		{name: "miso.source.datacenter", val: args.Datacenter},
	}
}

// generateListenerConfig adds a metrics listener and its cluster to args.
// prometheusTLS is true only for the Prometheus listener. The Prometheus TLS
// flags apply only to that listener.
func (c *BootstrapConfig) generateListenerConfig(args *BootstrapTplArgs, bindAddr, name, matchType, matchValue, prefixRewrite, prometheusBackendPort string, prometheusTLS bool) error {
	host, port, err := net.SplitHostPort(bindAddr)
	if err != nil {
		return fmt.Errorf("invalid %s bind address: %w", name, err)
	}

	// When prometheusBackendPort is not empty, the listener sends the
	// requests to a "prometheus_backend" cluster on that port. Else it sends
	// them to the "self_admin" cluster. The merged metrics feature of
	// consul-k8s uses this. Then the envoy_prometheus_bind_addr listener
	// sends the requests to the merged endpoint of the Envoy and service
	// metrics. The command makes this cluster one time only, because only the
	// call for c.PrometheusBindAddr sets prometheusBackendPort.
	clusterPort := args.AdminBindPort
	clusterName := selfAdminName
	if prometheusBackendPort != "" {
		clusterPort = prometheusBackendPort
		clusterName = "prometheus_backend"
	}
	clusterJSON := adminClusterJSON(clusterName, args.AdminBindAddress, clusterPort)

	// Enable TLS on the Prometheus listener when the user gives the
	// certificate and the private key. Do not enable it on the other
	// listeners. Two copies of the static secrets stop Envoy.
	var tlsConfig, sdsJSON string
	if prometheusTLS && args.PrometheusCertFile != "" {
		tlsConfig = prometheusTLSConfigJSON
		sdsJSON = prometheusSDSJSON(args)
	}

	l := adminListener{
		name:          name,
		host:          host,
		port:          port,
		matchType:     matchType,
		matchValue:    matchValue,
		clusterName:   clusterName,
		prefixRewrite: prefixRewrite,
		tlsConfig:     tlsConfig,
	}
	return appendListenerConfig(args, clusterJSON, l.json(), sdsJSON)
}

// appendListenerConfig appends the cluster, the listener and the secrets of
// a listener to args.
func appendListenerConfig(args *BootstrapTplArgs, clusterJSON, listenerJSON, sdsJSON string) error {
	// Do not append the same cluster two times. Envoy does not start with two
	// clusters of the same name.
	selfAdminClusterExists, err := containsSelfAdminCluster(args.StaticClustersJSON)
	if err != nil {
		return err
	}

	if args.StaticClustersJSON == "" {
		args.StaticClustersJSON = clusterJSON
	} else if !selfAdminClusterExists {
		args.StaticClustersJSON += ",\n" + clusterJSON
	}

	if args.StaticListenersJSON != "" {
		listenerJSON = ",\n" + listenerJSON
	}
	args.StaticListenersJSON += listenerJSON

	// Only the Prometheus listener can have secrets.
	if sdsJSON == "" {
		return nil
	}
	if args.StaticSecretsJSON != "" {
		sdsJSON = ",\n" + sdsJSON
	}
	args.StaticSecretsJSON += sdsJSON

	return nil
}

// adminClusterJSON returns the JSON of the static cluster that a metrics
// listener sends its requests to.
func adminClusterJSON(clusterName, clusterAddress, clusterPort string) string {
	return `{
		"name": "` + clusterName + `",
		"ignore_health_on_host_removal": false,
		"connect_timeout": "5s",
		"type": "STATIC",
		"http_protocol_options": {},
		"loadAssignment": {
			"clusterName": "` + clusterName + `",
			"endpoints": [
				{
					"lbEndpoints": [
						{
							"endpoint": {
								"address": {
									"socket_address": {
										"address": "` + clusterAddress + `",
										"port_value": ` + clusterPort + `
									}
								}
							}
						}
					]
				}
			]
		}
	}`
}

// prometheusTLSConfigJSON is the TLS part of a metrics listener. It starts
// with a comma.
const prometheusTLSConfigJSON = `,
				"transportSocket": {
					"name": "tls",
					"typedConfig": {
						"@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext",
						"commonTlsContext": {
							"tlsCertificateSdsSecretConfigs": [
								{
									"name": "prometheus_cert"
								}
							],
							"validationContextSdsSecretConfig": {
								"name": "prometheus_validation_context"
							}
						}
					}
				}`

// prometheusSDSJSON returns the JSON of the static TLS secrets of the
// Prometheus listener.
func prometheusSDSJSON(args *BootstrapTplArgs) string {
	sdsTemplate := `{
		"name": "prometheus_cert",
		"tlsCertificate": {
			"certificateChain": {
				"filename": "%s"
			},
			"privateKey": {
				"filename": "%s"
			}
		}
	},
	{
		"name": "prometheus_validation_context",
		"validationContext": {
			%s
		}
	}`
	var validationContext string
	if args.PrometheusCAPath != "" {
		validationContext = fmt.Sprintf(`"watchedDirectory": {
			"path": "%s"
		}`, args.PrometheusCAPath)
	} else {
		validationContext = fmt.Sprintf(`"trustedCa": {
			"filename": "%s"
		}`, args.PrometheusCAFile)
	}
	return fmt.Sprintf(sdsTemplate, args.PrometheusCertFile, args.PrometheusKeyFile, validationContext)
}

// adminListener holds the values of a metrics listener.
type adminListener struct {
	name          string
	host          string
	port          string
	matchType     string
	matchValue    string
	clusterName   string
	prefixRewrite string
	tlsConfig     string
}

// json returns the JSON of the listener.
func (l *adminListener) json() string {
	return `{
		"name": "` + l.name + `_listener",
		"address": {
			"socket_address": {
				"address": "` + l.host + `",
				"port_value": ` + l.port + `
			}
		},
		"filter_chains": [
			{
				"filters": [
					{
						"name": "envoy.filters.network.http_connection_manager",
						 "typedConfig": {
							"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
							"stat_prefix": "` + l.name + `",
							"codec_type": "HTTP1",
							"route_config": {
								"name": "self_admin_route",
								"virtual_hosts": [
									{
										"name": "self_admin",
										"domains": [
											"*"
										],
` + l.routesJSON() + `
									}
								]
							},
							"http_filters": [
								{
									"name": "envoy.filters.http.router",
									"typedConfig": {
									"@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"
									}
								}
							]
						}
					}
				]` + l.tlsConfig + `
			}
		]
	}`
}

// routesJSON returns the "routes" part of the listener JSON.
func (l *adminListener) routesJSON() string {
	return `										"routes": [
											{
												"match": {
													"` + l.matchType + `": "` + l.matchValue + `"
												},
												"route": {
													"cluster": "` + l.clusterName + `",
													"prefix_rewrite": "` + l.prefixRewrite + `"
												}
											},
											{
												"match": {
													"prefix": "/"
												},
												"direct_response": {
													"status": 404
												}
											}
										]`
}

// appendTelemetryCollectorConfig adds the config for a socket at the path
// <TelemetryCollectorBindSocketDir>/<hash of compound proxy ID>.sock. The
// file name is a hash of the compound proxy ID, for these reasons:
//
//   - The socket path must be unique for each proxy. Each Envoy proxy sends
//     its metrics to the collector through its own loopback listener at this
//     path. So the name contains the proxy ID.
//
//   - A UNIX domain socket path must have fewer than 104 characters. A b64
//     encoded SHA1 hash has 27 characters, and the extension has 5. The rest
//     is for the socket directory. The write of the directory path makes
//     sure that the path is not too long.
func appendTelemetryCollectorConfig(args *BootstrapTplArgs, telemetryCollectorBindSocketDir string) {
	// Use "default" for an empty namespace. The proxycfg package does the
	// same, and makes a dynamic listener at the same socket path through xDS.
	ns := args.Namespace
	if ns == "" {
		ns = "default"
	}
	id := ns + "_" + args.ProxyID

	sum := sha1.Sum([]byte(id)) //nolint:gosec // G401: the hash makes a short socket file name only. It is not for security.
	hash := base64.RawURLEncoding.EncodeToString(sum[:])
	socketPath := path.Join(telemetryCollectorBindSocketDir, hash+".sock")

	if args.StatsSinksJSON != "" {
		args.StatsSinksJSON += ",\n"
	}
	args.StatsSinksJSON += `{
		"name": "envoy.stat_sinks.metrics_service",
		"typed_config": {
		  "@type": "type.googleapis.com/envoy.config.metrics.v3.MetricsServiceConfig",
		  "transport_api_version": "V3",
		  "grpc_service": {
			"envoy_grpc": {
			  "cluster_name": "consul_telemetry_collector_loopback"
			}
		  },
		  "emit_tags_as_labels": true
		}
	  }`

	if args.StaticClustersJSON != "" {
		args.StaticClustersJSON += ",\n"
	}
	args.StaticClustersJSON += fmt.Sprintf(`{
		"name": "consul_telemetry_collector_loopback",
		"type": "STATIC",
		"http2_protocol_options": {},
		"loadAssignment": {
		  "clusterName": "consul_telemetry_collector_loopback",
		  "endpoints": [
			{
			  "lbEndpoints": [
				{
				  "endpoint": {
					"address": {
					  "pipe": {
						"path": "%s"
					  }
					}
				  }
				}
			  ]
			}
		  ]
		}
	  }`, socketPath)
}

func containsSelfAdminCluster(clustersJSON string) (bool, error) {
	clusterNames := []struct {
		Name string
	}{}

	// StaticClustersJSON is a list of clusters with commas between them.
	// So put it in JSON array brackets.
	err := json.Unmarshal([]byte("["+clustersJSON+"]"), &clusterNames)
	if err != nil {
		return false, fmt.Errorf("failed to parse static clusters: %w", err)
	}

	for _, cluster := range clusterNames {
		if cluster.Name == selfAdminName {
			return true, nil
		}
	}

	return false, nil
}
