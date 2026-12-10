package whac

// Allowlist entries for false positives: test fixtures and documented examples.
// Rotate a real secret. Do not allowlist it.
// Add one entry for each finding, with the reason.

allowlist: fingerprints: "whac1:e01a548d39fa8b96b55e4f07280f59f344a1cd972863d8db33c491271f3c500b": "Test-only TLS key in test/client_certs/client.key and test/client_certs/dc1-client-consul-0-key.pem. test/client_certs/generate.sh makes it. The key protects no real system."

allowlist: fingerprints: "whac1:88c17f196910f5ae8580974b978b625bc140e617c3f68654bf6b20f8f7938cfd": "Test-only TLS key in test/client_certs/consul-agent-ca-key.pem and test/client_certs/rootca.key. test/client_certs/generate.sh makes it. The key protects no real system."

allowlist: fingerprints: "whac1:8106c4917c40e33b31f6e8bcd573ac7ff2de9471705fd1c569a47674dbcbaec9": "Test-only TLS key in test/client_certs/dc1-server-consul-0-key.pem and test/client_certs/server.key. test/client_certs/generate.sh makes it. The key protects no real system."
