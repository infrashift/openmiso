#!/bin/bash
# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0

set -e

openssl req -new -sha256 -nodes -out ../key/ourdomain.csr -newkey rsa:2048 -keyout ../key/ourdomain.key -config ../key/ourdomain.cfg
openssl ca -batch -config myca.conf -notext -in ../key/ourdomain.csr -out ../key/ourdomain.cer
rm ../key/ourdomain.csr

# ourdomain_server.cer has no subject and the critical SAN server.dc1.miso.
# It keeps the key in ourdomain_server.key.
openssl req -new -sha256 -key ../key/ourdomain_server.key -subj "/" -out ../key/ourdomain_server.csr
openssl x509 -req -sha256 -days 36500 -in ../key/ourdomain_server.csr -CA root.cer -CAkey privkey.pem -set_serial "0x$(openssl rand -hex 16)" -extfile ../key/ourdomain_server.ext -out ../key/ourdomain_server.cer
rm ../key/ourdomain_server.csr
