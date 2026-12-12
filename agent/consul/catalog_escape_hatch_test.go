// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/acl/resolver"
	"github.com/infrashift/openmiso/agent/structs"
)

// TestServicePreApply_EnvoyEscapeHatch checks that the catalog and the
// transaction endpoints need mesh:write for raw Envoy configuration.
func TestServicePreApply_EnvoyEscapeHatch(t *testing.T) {
	t.Parallel()

	newAuthz := func(rules string) resolver.Result {
		policy, err := acl.NewPolicyFromSource(rules, nil, nil)
		require.NoError(t, err)
		authz, err := acl.NewPolicyAuthorizerWithDefaults(acl.DenyAll(), []*acl.Policy{policy}, nil)
		require.NoError(t, err)
		return resolver.Result{Authorizer: authz}
	}
	const rules = `
		service: {
			web: policy:                 "write"
			"web-sidecar-proxy": policy: "write"
		}
	`
	serviceWrite := newAuthz(rules)
	meshWrite := newAuthz(rules + `mesh: "write"`)

	proxy := &structs.NodeService{
		Kind:    structs.ServiceKindConnectProxy,
		ID:      "web-sidecar-proxy",
		Service: "web-sidecar-proxy",
		Port:    21000,
		Proxy: structs.ConnectProxyConfig{
			DestinationServiceName: "web",
			Upstreams: structs.Upstreams{{
				DestinationName: "db",
				LocalBindPort:   9000,
				Config:          map[string]interface{}{"connect_timeout_ms": 100},
			}},
		},
	}
	fill := proxy.FillAuthzContext
	require.NoError(t, servicePreApply(proxy, serviceWrite, fill))

	proxy.Proxy.Upstreams[0].Config["envoy_cluster_json"] = "{}"
	err := servicePreApply(proxy, serviceWrite, fill)
	require.True(t, acl.IsErrPermissionDenied(err), "got %v", err)
	require.NoError(t, servicePreApply(proxy, meshWrite, fill))
}

// TestServicePreApply_NoNameNoID checks that a service with no name and no ID
// gets a clear error.
func TestServicePreApply_NoNameNoID(t *testing.T) {
	t.Parallel()

	svc := &structs.NodeService{Port: 8080}
	err := servicePreApply(svc, resolver.Result{Authorizer: acl.ManageAll()}, svc.FillAuthzContext)
	require.ErrorContains(t, err, "must provide service name")
}
