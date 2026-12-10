package whac

// Allowlist entries for false positives: test fixtures and documented examples.
// Rotate a real secret. Do not allowlist it.
// Add one entry for each finding, with the reason.

allowlist: fingerprints: "whac1:e01a548d39fa8b96b55e4f07280f59f344a1cd972863d8db33c491271f3c500b": "Test-only TLS key in test/client_certs/client.key and test/client_certs/dc1-client-consul-0-key.pem. test/client_certs/generate.sh makes it. The key protects no real system."

allowlist: fingerprints: "whac1:88c17f196910f5ae8580974b978b625bc140e617c3f68654bf6b20f8f7938cfd": "Test-only TLS key in test/client_certs/consul-agent-ca-key.pem and test/client_certs/rootca.key. test/client_certs/generate.sh makes it. The key protects no real system."

allowlist: fingerprints: "whac1:8106c4917c40e33b31f6e8bcd573ac7ff2de9471705fd1c569a47674dbcbaec9": "Test-only TLS key in test/client_certs/dc1-server-consul-0-key.pem and test/client_certs/server.key. test/client_certs/generate.sh makes it. The key protects no real system."
allowlist: fingerprints: "whac1:2250148ea01eaca75ff36f9067bf68adcb9f0da37066087d85fe585649efcdc4": "agent/agent.go: cfg.ConnectCAAuthFileDirs gets the directory list runtimeCfg.ConnectCAAuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:c7431e2d0e856a9d7bcb1028e63222d7a64afaabef2317a7420211835b0ae04b": "agent/config/builder.go: ConnectCAAuthFileDirs gets the result of connectCAAuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:eb6826b05ed6346fa876a1a4ab5fa2282586a216e107427bb11f6661941a5a0d": "agent/connect/ca/provider_vault.go: v.authFileDirs gets cfg.AuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:233baf6233179381a61913366aa41670919be1c2d58684438bf709bb8ae94319": "agent/consul/leader_connect_ca.go: AuthFileDirs gets c.serverConf.ConnectCAAuthFileDirs in three ProviderConfig values. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:f0e9fabf90acbbb502f68ec17170ffd19bf820f562ea86af07bcf9ebc804b923": "agent/agent_leaf_acl_test.go: token gets a new structs.ACLToken value in a test. The value has no secret."
allowlist: fingerprints: "whac1:9abf74d4000f4adb3ebabc0aab2ff826e5004beead60da1d81b2a291bdcaf435": "agent/agent_leaf_acl_test.go: writeToken and readToken get the result of createLeafTestToken in a test. The test agent makes the token. The token protects no real system."
allowlist: fingerprints: "whac1:733c2a31314774dc5ef571c2a58c126d12d3e60d8c0d04f0952299cd9a3dbcf2": "agent/xds/listeners_apigateway_tls_test.go: PrivateKey gets the name of the test constant gatewayTestPrivateKey. The key of that constant protects no real system."
