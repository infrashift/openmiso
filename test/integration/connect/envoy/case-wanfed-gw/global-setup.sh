#!/bin/bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0


# initialize the outputs for each dc
for dc in primary secondary; do
    rm -rf "workdir/${dc}/tls"
    mkdir -p "workdir/${dc}/tls"
done

container="consul-envoy-integ-tls-init--${CASE_NAME}"

scriptlet="
mkdir /out ;
cd /out ;
miso tls ca create ;
miso tls cert create -dc=primary -server -node=pri ;
miso tls cert create -dc=secondary -server -node=sec
"

ce rm -f "$container" &>/dev/null || true
ce run -i --net=none --name="$container" miso:local sh -c "${scriptlet}"

# primary
for f in \
    miso-agent-ca.pem \
    primary-server-miso-0-key.pem \
    primary-server-miso-0.pem \
    ; do
    ce cp "${container}:/out/$f" workdir/primary/tls
done

# secondary
for f in \
    miso-agent-ca.pem \
    secondary-server-miso-0-key.pem \
    secondary-server-miso-0.pem \
    ; do
    ce cp "${container}:/out/$f" workdir/secondary/tls
done

# Private keys have 600 perms but tests are run as another user
chmod 666 workdir/primary/tls/primary-server-miso-0-key.pem
chmod 666 workdir/secondary/tls/secondary-server-miso-0-key.pem

ce rm -f "$container" >/dev/null || true
