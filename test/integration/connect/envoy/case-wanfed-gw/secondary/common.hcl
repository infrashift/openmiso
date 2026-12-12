# Copyright (c) HashiCorp, Inc.
# SPDX-License-Identifier: MPL-2.0

tls {
  internal_rpc {
    ca_file                = "/workdir/secondary/tls/miso-agent-ca.pem"
    cert_file              = "/workdir/secondary/tls/secondary-server-miso-0.pem"
    key_file               = "/workdir/secondary/tls/secondary-server-miso-0-key.pem"
    verify_incoming        = true
    verify_outgoing        = true
    verify_server_hostname = true
  }
}
