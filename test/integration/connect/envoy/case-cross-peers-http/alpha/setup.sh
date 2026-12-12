#!/bin/bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0


set -euo pipefail

upsert_config_entry alpha '
kind: "proxy-defaults"
name: "global"
config: protocol: "http"
'

upsert_config_entry alpha '
kind: "exported-services"
name: "default"
services: [{
	name: "s2"
	consumers: [{
		peer: "alpha-to-primary"
	}]
}]
'

upsert_config_entry alpha '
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

register_services alpha

gen_envoy_bootstrap s2 19002 alpha
gen_envoy_bootstrap mesh-gateway 19003 alpha true
