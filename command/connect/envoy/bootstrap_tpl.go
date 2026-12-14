// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package envoy

// BootstrapTplArgs is the set of arguments that the Envoy bootstrap template
// can use.
type BootstrapTplArgs struct {
	GRPC

	// ProxyCluster is the cluster name for the Envoy `node` specification.
	// Usually it is the same as the ProxyID.
	ProxyCluster string

	// ProxyID is the ID of the proxy service instance on the local agent.
	// Envoy must use it as `node.id`. Then the agent sends the correct
	// configuration.
	ProxyID string

	// NodeName is the name of the node where the proxy service instance has
	// its registration.
	NodeName string

	// ProxySourceService is the service name for the source service label of
	// this proxy instance. For a sidecar, it is the
	// Proxy.DestinationServiceName. For a gateway, it is the service name of
	// the proxy service.
	ProxySourceService string

	// AgentCAPEM is the CA that verifies the gRPC service of the local agent
	// when TLS is on.
	AgentCAPEM string

	// AdminAccessLogConfig holds the Envoy access log configurations of the
	// admin interface, as strings.
	AdminAccessLogConfig []string

	// AdminAccessLogPath is the path of the access log of the admin server.
	// For no access log, use "/dev/null". The default is "/dev/null".
	// AdminAccessLogConfig replaces this value.
	//
	// Deprecated: use AdminAccessLogConfig.
	AdminAccessLogPath string

	// AdminBindAddress is the bind address of the Envoy admin server.
	AdminBindAddress string

	// AdminBindPort is the bind port of the Envoy admin server.
	AdminBindPort string

	// LocalAgentClusterName is the cluster name for the gRPC service of the
	// local agent. Use it only for this service.
	LocalAgentClusterName string

	// Token is the ACL token for the gRPC discovery requests. When it is not
	// empty, put it in the "initial_metadata" of the gRPC service with the
	// key "x-miso-token". The agent uses it to authorize the discovery
	// streams.
	Token string

	// StaticClustersJSON is a JSON string of valid Cluster definitions. The
	// template appends them to the "static_resources.clusters" list. The
	// cluster names must be unique. xDS uses the service names as cluster
	// names, because this makes the metrics simpler. So use a cluster name
	// that is not also a service name. Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/api/v2/cds.proto.
	StaticClustersJSON string

	// StaticListenersJSON is a JSON string with zero or more Listener
	// definitions. The template appends them to the
	// "static_resources.listeners" list. Give one listener as a plain object.
	// Put a comma between two or more listeners, as in a JSON array.
	// Refer to https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/api/v2/lds.proto.
	StaticListenersJSON string

	// StatsSinksJSON is the body of the `stats_sinks` array at the top level
	// of the bootstrap config. Its format can change with the Envoy version.
	// Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/metrics/v2/stats.proto#config-metrics-v2-statssink.
	StatsSinksJSON string

	// StatsConfigJSON is a JSON object. It is the body of the `stats_config`
	// field at the top level of the bootstrap config. Its format can change
	// with the Envoy version. Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/metrics/v2/stats.proto#envoy-api-msg-config-metrics-v2-statsconfig.
	StatsConfigJSON string

	// StaticSecretsJSON is a JSON string with zero or more Secret definitions.
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/secret.proto#envoy-v3-api-msg-extensions-transport-sockets-tls-v3-secret
	StaticSecretsJSON string

	// StatsFlushInterval is the time between two flushes of the Envoy stats.
	// It has the proto3 "duration" string format, for example "1.12s". Refer
	// to https://developers.google.com/protocol-buffers/docs/proto3#json and
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/bootstrap/v2/bootstrap.proto#bootstrap
	StatsFlushInterval string

	// TracingConfigJSON is a JSON object. It is the body of the `tracing`
	// field at the top level of the bootstrap config. Its format can change
	// with the Envoy version. Refer to
	// https://www.envoyproxy.io/docs/envoy/v1.9.0/api-v2/config/trace/v2/trace.proto.
	TracingConfigJSON string

	// Namespace is the namespace of the proxy service instance on the agent.
	Namespace string

	// Partition is the partition of the proxy service instance on the agent.
	Partition string

	// Datacenter is the datacenter where the proxy service instance has its
	// registration.
	Datacenter string

	// PrometheusBackendPort is the port of a "prometheus_backend" cluster.
	// The envoy_prometheus_bind_addr listener sends its requests to this
	// cluster.
	PrometheusBackendPort string

	// PrometheusScrapePath is the path of the metrics on the
	// envoy_prometheus_bind_addr listener.
	PrometheusScrapePath string

	// PrometheusCAFile is the path to a CA file. Envoy uses it for TLS on the
	// Prometheus metrics endpoint. It applies only when the proxy config sets
	// envoy_prometheus_bind_addr.
	PrometheusCAFile string

	// PrometheusCAPath is the path to a directory of CA certificates. Envoy
	// uses it for the Prometheus metrics endpoint. It applies only when the
	// proxy config sets envoy_prometheus_bind_addr.
	PrometheusCAPath string

	// PrometheusCertFile is the path to a certificate file. Envoy uses it for
	// TLS on the Prometheus metrics endpoint. It applies only when the proxy
	// config sets envoy_prometheus_bind_addr.
	PrometheusCertFile string

	// PrometheusKeyFile is the path to a private key file. Envoy uses it for
	// TLS on the Prometheus metrics endpoint. It applies only when the proxy
	// config sets envoy_prometheus_bind_addr.
	PrometheusKeyFile string
}

// GRPC holds the gRPC settings for the bootstrap template.
type GRPC struct {
	// AgentAddress is the IP address of the local agent where the proxy
	// instance has its registration.
	AgentAddress string

	// AgentPort is the gRPC port of the local agent.
	AgentPort string

	// AgentTLS is true when the proxy must use TLS for the gRPC service of
	// the local agent.
	AgentTLS bool

	// AgentSocket is the path to a Unix socket for the gRPC endpoint of the
	// local agent. An empty value (the default) disables it. When the value
	// is not empty, Envoy uses it, not AgentAddress and AgentPort.
	AgentSocket string
}

// bootstrapTemplate sets '"ignore_health_on_host_removal": false' only to
// make Envoy see a v3 bootstrap config.
const bootstrapTemplate = `{
  "admin": {
	{{- if (not .AdminAccessLogConfig) }}
    "access_log_path": "{{ .AdminAccessLogPath }}",
	{{- end}}
	{{- if .AdminAccessLogConfig }}
    "access_log": [
	{{- range $index, $element := .AdminAccessLogConfig}}
        {{if $index}},{{end}}
        {{$element}}
    {{end}}],
	{{- end}}
    "address": {
      "socket_address": {
        "address": "{{ .AdminBindAddress }}",
        "port_value": {{ .AdminBindPort }}
      }
    }
  },
  "node": {
    "cluster": "{{ .ProxyCluster }}",
    "id": "{{ .ProxyID }}",
    "metadata": {
      {{- if .NodeName }}
      "node_name": "{{ .NodeName }}",
      {{- end }}
      "namespace": "{{if ne .Namespace ""}}{{ .Namespace }}{{else}}default{{end}}",
      "partition": "{{if ne .Partition ""}}{{ .Partition }}{{else}}default{{end}}"
    }
  },
  "layered_runtime": {
    "layers": [
      {
        "name": "base",
        "static_layer": {
          "re2.max_program_size.error_level": 1048576
        }
      }
    ]
  },
  "static_resources": {
    "clusters": [
      {
        "name": "{{ .LocalAgentClusterName }}",
        "ignore_health_on_host_removal": false,
        "connect_timeout": "1s",
        "type": "STATIC",
        {{- if .AgentTLS -}}
        "transport_socket": {
          "name": "tls",
          "typed_config": {
            "@type": "type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext",
            "common_tls_context": {
              "validation_context": {
                "trusted_ca": {
                  "inline_string": "{{ .AgentCAPEM }}"
                }
              }
            }
          }
        },
        {{- end }}
        "http2_protocol_options": {},
        "loadAssignment": {
          "clusterName": "{{ .LocalAgentClusterName }}",
          "endpoints": [
            {
              "lbEndpoints": [
                {
                  "endpoint": {
                    "address": {
                      {{- if .AgentSocket -}}
                      "pipe": {
                        "path": "{{ .AgentSocket }}"
                      }
                      {{- else -}}
                      "socket_address": {
                        "address": "{{ .AgentAddress }}",
                        "port_value": {{ .AgentPort }}
                      }
                      {{- end -}}
                    }
                  }
                }
              ]
            }
          ]
        }
      }
      {{- if .StaticClustersJSON -}}
      ,
      {{ .StaticClustersJSON }}
      {{- end }}
    ]{{- if .StaticListenersJSON -}}
    ,
    "listeners": [
      {{ .StaticListenersJSON }}
    ]
    {{- end }}
    {{- if .StaticSecretsJSON -}}
    ,
    "secrets": [
      {{ .StaticSecretsJSON }}
    ]
    {{- end }}
  },
  {{- if .StatsSinksJSON }}
  "stats_sinks": [
    {{ .StatsSinksJSON }}
  ],
  {{- end }}
  {{- if .StatsConfigJSON }}
  "stats_config": {{ .StatsConfigJSON }},
  {{- end }}
  {{- if .StatsFlushInterval }}
  "stats_flush_interval": "{{ .StatsFlushInterval }}",
  {{- end }}
  {{- if .TracingConfigJSON }}
  "tracing": {{ .TracingConfigJSON }},
  {{- end }}
  "dynamic_resources": {
    "lds_config": {
      "ads": {},
      "initial_fetch_timeout": "0s",
      "resource_api_version": "V3"
    },
    "cds_config": {
      "ads": {},
      "initial_fetch_timeout": "0s",
      "resource_api_version": "V3"
    },
    "ads_config": {
      "api_type": "DELTA_GRPC",
      "transport_api_version": "V3",
      "grpc_services": {
        "initial_metadata": [
          {
            "key": "x-miso-token",
            "value": "{{ .Token }}"
          }
        ],
        "envoy_grpc": {
          "cluster_name": "{{ .LocalAgentClusterName }}"
        }
      }
    }
  }
}
`
