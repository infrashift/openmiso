#!/bin/bash
# SPDX-License-Identifier: MPL-2.0

set -euo pipefail

# The test makes the certificates at each run. The verify step moves the files in
# certs/new to certs/.
CERT_DIR=workdir/primary/data/certs
mkdir -p "$CERT_DIR/new"

make_cert() {
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 \
    -subj "/CN=$2" -addext "subjectAltName=DNS:$3" \
    -keyout "$CERT_DIR/$1.key" -out "$CERT_DIR/$1.crt" 2>/dev/null
  # The user of the Envoy container is not the user of this script.
  chmod 0644 "$CERT_DIR/$1.key" "$CERT_DIR/$1.crt"
}

make_cert one one.example.com one.example.com
make_cert two two.example.com two.example.com
make_cert inline inline.example.com inline.example.com
make_cert new/one renewed.example.com one.example.com

upsert_config_entry primary '
kind:        "file-system-certificate"
name:        "one"
certificate: "/workdir/primary/data/certs/one.crt"
private_key: "/workdir/primary/data/certs/one.key"
'

upsert_config_entry primary '
kind:        "file-system-certificate"
name:        "two"
certificate: "/workdir/primary/data/certs/two.crt"
private_key: "/workdir/primary/data/certs/two.key"
'

upsert_config_entry primary "
kind:        \"inline-certificate\"
name:        \"inline\"
certificate: \"\"\"
$(sed 's/^/\t/' "$CERT_DIR/inline.crt")
	\"\"\"
private_key: \"\"\"
$(sed 's/^/\t/' "$CERT_DIR/inline.key")
	\"\"\"
"

upsert_config_entry primary '
kind: "api-gateway"
name: "api-gateway"
listeners: [{
	name:     "listener-one"
	port:     9999
	protocol: "http"
	tls: certificates: [{
		kind: "file-system-certificate"
		name: "one"
	}, {
		kind: "file-system-certificate"
		name: "two"
	}, {
		kind: "inline-certificate"
		name: "inline"
	}]
}]
'

upsert_config_entry primary '
Kind: "proxy-defaults"
Name: "global"
Config: protocol: "http"
'

upsert_config_entry primary '
kind: "http-route"
name: "api-gateway-route-one"
rules: [{
	services: [{
		name: "s1"
	}]
}]
parents: [{
	name:        "api-gateway"
	sectionName: "listener-one"
}]
'

upsert_config_entry primary '
kind: "service-intentions"
name: "s1"
sources: {
	name:   "api-gateway"
	action: "allow"
}
'

register_services primary

gen_envoy_bootstrap api-gateway 20000 primary true
gen_envoy_bootstrap s1 19000
