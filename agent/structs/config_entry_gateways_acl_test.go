// SPDX-License-Identifier: MPL-2.0

package structs

import "testing"

// TestGatewayConfigEntries_ACLs checks the write rights of the gateway
// entries (ADR-0037). mesh:write allows each write. Without it, the token
// needs service:write on the gateway. A terminating gateway also needs
// service:write on each linked service. An ingress gateway also needs
// service:read on each service of its listeners. A wildcard service needs
// mesh:write.
func TestGatewayConfigEntries_ACLs(t *testing.T) {
	type testACL = configEntryTestACL

	ingress := func(protocol string, services ...string) *IngressGatewayConfigEntry {
		entry := &IngressGatewayConfigEntry{Kind: IngressGateway, Name: "edge"}
		listener := IngressListener{Port: 8080, Protocol: protocol}
		for _, name := range services {
			listener.Services = append(listener.Services, IngressService{Name: name})
		}
		entry.Listeners = []IngressListener{listener}
		return entry
	}
	terminating := func(services ...string) *TerminatingGatewayConfigEntry {
		entry := &TerminatingGatewayConfigEntry{Kind: TerminatingGateway, Name: "egress"}
		for _, name := range services {
			entry.Services = append(entry.Services, LinkedService{Name: name})
		}
		return entry
	}

	cases := []configEntryACLTestCase{
		{
			name:           "ingress-gateway",
			entry:          ingress("http", "web", "api"),
			expectServices: []ServiceID{{ID: "api"}, {ID: "web"}},
			expectACLs: []testACL{
				{name: "no-authz", authorizer: newTestAuthz(t, ``)},
				{name: "mesh write", authorizer: newTestAuthz(t, `mesh: "write"`), canWrite: true},
				{
					name:       "gateway write only",
					authorizer: newTestAuthz(t, `service: edge: policy: "write"`),
					canRead:    true,
				},
				{
					name: "gateway write and one service read",
					authorizer: newTestAuthz(t, `
						service: edge: policy: "write"
						service: web: policy: "read"
					`),
					canRead: true,
				},
				{
					name: "gateway write and the services read",
					authorizer: newTestAuthz(t, `
						service: edge: policy: "write"
						service_prefix: "": policy: "read"
					`),
					canRead:  true,
					canWrite: true,
				},
				{
					name:       "services read only",
					authorizer: newTestAuthz(t, `service_prefix: "": policy: "read"`),
					canRead:    true,
				},
				{
					name: "mesh read and gateway read",
					authorizer: newTestAuthz(t, `
						mesh: "read"
						service: edge: policy: "read"
					`),
					canRead: true,
				},
			},
		},
		{
			name:  "ingress-gateway with a wildcard",
			entry: ingress("http", WildcardSpecifier),
			expectACLs: []testACL{
				{
					name:       "gateway write and all services write",
					authorizer: newTestAuthz(t, `service_prefix: "": policy: "write"`),
					canRead:    true,
				},
				{name: "mesh write", authorizer: newTestAuthz(t, `mesh: "write"`), canWrite: true},
			},
		},
		{
			name:  "terminating-gateway",
			entry: terminating("llm", "db"),
			expectACLs: []testACL{
				{name: "no-authz", authorizer: newTestAuthz(t, ``)},
				{name: "mesh write", authorizer: newTestAuthz(t, `mesh: "write"`), canWrite: true},
				{
					name: "gateway write and the services read",
					authorizer: newTestAuthz(t, `
						service: egress: policy: "write"
						service_prefix: "": policy: "read"
					`),
					canRead: true,
				},
				{
					name: "gateway write and one service write",
					authorizer: newTestAuthz(t, `
						service: egress: policy: "write"
						service: llm: policy: "write"
					`),
					canRead: true,
				},
				{
					name: "gateway write and the services write",
					authorizer: newTestAuthz(t, `
						service: egress: policy: "write"
						service: llm: policy: "write"
						service: db: policy: "write"
					`),
					canRead:  true,
					canWrite: true,
				},
				{
					name: "the services write without the gateway",
					authorizer: newTestAuthz(t, `
						service: llm: policy: "write"
						service: db: policy: "write"
					`),
				},
			},
		},
		{
			name:  "terminating-gateway with a wildcard",
			entry: terminating(WildcardSpecifier),
			expectACLs: []testACL{
				{
					name:       "all services write",
					authorizer: newTestAuthz(t, `service_prefix: "": policy: "write"`),
					canRead:    true,
				},
				{name: "mesh write", authorizer: newTestAuthz(t, `mesh: "write"`), canWrite: true},
			},
		},
		{
			name:  "terminating-gateway without services",
			entry: terminating(),
			expectACLs: []testACL{
				{
					name:       "gateway write",
					authorizer: newTestAuthz(t, `service: egress: policy: "write"`),
					canRead:    true,
					canWrite:   true,
				},
				{name: "no-authz", authorizer: newTestAuthz(t, ``)},
			},
		},
	}

	testConfigEntries_ListRelatedServices_AndACLs(t, cases)
}
