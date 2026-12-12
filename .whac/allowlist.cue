package whac

// Allowlist entries for false positives: test fixtures and documented examples.
// Rotate a real secret. Do not allowlist it.
// Add one entry for each finding, with the reason.

allowlist: fingerprints: "whac1:f8895ed6b94316a1563c013029a4d7bce1efc6c8ca2c65d089ef7d1362e83d93": "Test-only TLS key in test/client_certs/client.key and test/client_certs/dc1-client-miso-0-key.pem. test/client_certs/generate.sh makes it. The key protects no real system."
allowlist: fingerprints: "whac1:4f080d29fc3a81c6c6d0964d3ce91b05fcae0b147f52dcde37522ef1b3b5f9f6": "Test-only TLS key in test/client_certs/miso-agent-ca-key.pem and test/client_certs/rootca.key. test/client_certs/generate.sh makes it. The key protects no real system."
allowlist: fingerprints: "whac1:33282a1f24b063e0a91d5879d940b35b41975b6d3d010dd013c7f95835baeb3a": "Test-only TLS key in test/client_certs/dc1-server-miso-0-key.pem and test/client_certs/server.key. test/client_certs/generate.sh makes it. The key protects no real system."
allowlist: fingerprints: "whac1:e744df2c79110771aa834d95b37aa3559dc65f4d3142e80850b89cc077886fa3": "Test-only TLS key in test/hostname/Alice.key. test/hostname/generate.sh makes it with the test CA of test/hostname. The key protects no real system."
allowlist: fingerprints: "whac1:9f13b942c613842b9a8a60a0358875ac19809bd6850598d299ecd34c5530672b": "Test-only TLS key in test/hostname/Betty.key. test/hostname/generate.sh makes it with the test CA of test/hostname. The key protects no real system."
allowlist: fingerprints: "whac1:1d32f6e92e11ea8792efa5c6b340ce580dc9ab903cf7146ba07597fc42e5c61d": "Test-only TLS key in test/hostname/Bob.key. test/hostname/generate.sh makes it with the test CA of test/hostname. The key protects no real system."
allowlist: fingerprints: "whac1:de69ede8fd955ee9618377207471bf3f3b9fede964ef715af5235b80da4713d1": "Test-only TLS key in test/hostname/Bonnie.key. test/hostname/generate.sh makes it with the test CA of test/hostname. The key protects no real system."
allowlist: fingerprints: "whac1:a58eb1c6f588e462c86388d5c002d0cd7fc4a1f3d226c02c76ef0c8e7aeee34b": "api/api.go: HTTPTokenFileEnvName is the name of the environment variable MISO_HTTP_TOKEN_FILE, not a secret."
allowlist: fingerprints: "whac1:90602125e4eebcd274baa4207b6fb6cc34dac54943a92315a111575c7d8d3c5a": "command/connect/envoy/envoy_test.go: the test sets MISO_HTTP_TOKEN_FILE to the path of a test token file, not a secret."

allowlist: fingerprints: "whac1:2250148ea01eaca75ff36f9067bf68adcb9f0da37066087d85fe585649efcdc4": "agent/agent.go: cfg.ConnectCAAuthFileDirs gets the directory list runtimeCfg.ConnectCAAuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:c7431e2d0e856a9d7bcb1028e63222d7a64afaabef2317a7420211835b0ae04b": "agent/config/builder.go: ConnectCAAuthFileDirs gets the result of connectCAAuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:eb6826b05ed6346fa876a1a4ab5fa2282586a216e107427bb11f6661941a5a0d": "agent/connect/ca/provider_vault.go: v.authFileDirs gets cfg.AuthFileDirs. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:233baf6233179381a61913366aa41670919be1c2d58684438bf709bb8ae94319": "agent/consul/leader_connect_ca.go: AuthFileDirs gets c.serverConf.ConnectCAAuthFileDirs in three ProviderConfig values. The value is a list of paths, not a secret."
allowlist: fingerprints: "whac1:f0e9fabf90acbbb502f68ec17170ffd19bf820f562ea86af07bcf9ebc804b923": "agent/agent_leaf_acl_test.go: token gets a new structs.ACLToken value in a test. The value has no secret."
allowlist: fingerprints: "whac1:9abf74d4000f4adb3ebabc0aab2ff826e5004beead60da1d81b2a291bdcaf435": "agent/agent_leaf_acl_test.go: writeToken and readToken get the result of createLeafTestToken in a test. The test agent makes the token. The token protects no real system."
allowlist: fingerprints: "whac1:733c2a31314774dc5ef571c2a58c126d12d3e60d8c0d04f0952299cd9a3dbcf2": "agent/xds/listeners_apigateway_tls_test.go: PrivateKey gets the name of the test constant gatewayTestPrivateKey. The key of that constant protects no real system."
allowlist: fingerprints: "whac1:a9f8e1ad5ddfed7bfd3a38fad247956fd8157b6d653b39434ca402cb6c97e4bb": "agent/connect/ca/provider_aws_fake_test.go: CertificateAuthority gets a fake PCA description with a status in a test. The value has no secret."
