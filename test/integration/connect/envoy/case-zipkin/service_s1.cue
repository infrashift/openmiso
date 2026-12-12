// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

services: [{
	name: "s1"
	port: 8080
	connect: sidecar_service: proxy: {
		upstreams: [{
			destination_name: "s2"
			local_bind_port:  5000
			config: protocol: "http"
		}]
		config: {
			protocol:                         "http"
			envoy_tracing_json:               "{\n  \"http\": {\n    \"name\": \"envoy.tracers.zipkin\",\n    \"typedConfig\": {\n      \"@type\": \"type.googleapis.com/envoy.config.trace.v3.ZipkinConfig\",\n      \"collector_cluster\": \"zipkin\",\n      \"collector_endpoint_version\": \"HTTP_JSON\",\n      \"collector_endpoint\": \"/api/v1/spans\",\n      \"shared_span_context\": false\n    }\n  }\n}\n"
			envoy_extra_static_clusters_json: "{\n  \"name\": \"zipkin\",\n  \"type\": \"STRICT_DNS\",\n  \"connect_timeout\": \"5s\",\n  \"load_assignment\": {\n    \"cluster_name\": \"zipkin\",\n    \"endpoints\": [\n      {\n        \"lb_endpoints\": [\n          {\n            \"endpoint\": {\n              \"address\": {\n                \"socket_address\": {\n                  \"address\": \"127.0.0.1\",\n                  \"port_value\": 9411\n                }\n              }\n            }\n          }\n        ]\n      }\n    ]\n  }\n}\n"
		}
	}
}]
