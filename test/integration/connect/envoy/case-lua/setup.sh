#!/bin/bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0


set -eEuo pipefail

upsert_config_entry primary '
Kind:     "service-defaults"
Name:     "s2"
Protocol: "http"
EnvoyExtensions: [{
	Name: "builtin/lua"
	Arguments: {
		ProxyType: "connect-proxy"
		Listener:  "inbound"
		Script:    "function envoy_on_request(request_handle)\n  meta = request_handle:streamInfo():dynamicMetadata()\n  m = meta:get(\"miso\")\n  request_handle:headers():add(\"x-miso-service\", m[\"service\"])\n  request_handle:headers():add(\"x-miso-namespace\", m[\"namespace\"])\n  request_handle:headers():add(\"x-miso-datacenter\", m[\"datacenter\"])\n  request_handle:headers():add(\"x-miso-trust-domain\", m[\"trust-domain\"])\nend\n"
	}
}]
'

upsert_config_entry primary '
Kind:     "service-defaults"
Name:     "s1"
Protocol: "tcp"
EnvoyExtensions: [{
	Name: "builtin/lua"
	Arguments: {
		ProxyType: "connect-proxy"
		Listener:  "inbound"
		Script:    "function envoy_on_request(request_handle)\n  meta = request_handle:streamInfo():dynamicMetadata()\n  m = meta:get(\"miso\")\n  request_handle:headers():add(\"x-miso-service\", m[\"service\"])\n  request_handle:headers():add(\"x-miso-namespace\", m[\"namespace\"])\n  request_handle:headers():add(\"x-miso-datacenter\", m[\"datacenter\"])\n  request_handle:headers():add(\"x-miso-trust-domain\", m[\"trust-domain\"])\nend\n"
	}
}]
'

register_services primary

gen_envoy_bootstrap s1 19000 primary
gen_envoy_bootstrap s2 19001 primary
