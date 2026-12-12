// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

func escapeHatchTestAuthz(t *testing.T, rules string) acl.Authorizer {
	t.Helper()
	policy, err := acl.NewPolicyFromSource(rules, nil, nil)
	require.NoError(t, err)
	authz, err := acl.NewPolicyAuthorizerWithDefaults(acl.DenyAll(), []*acl.Policy{policy}, nil)
	require.NoError(t, err)
	return authz
}

// TestACL_vetServiceRegister_EnvoyEscapeHatch checks that the agent needs
// mesh:write to register a proxy with raw Envoy configuration.
func TestACL_vetServiceRegister_EnvoyEscapeHatch(t *testing.T) {
	t.Parallel()
	a := NewTestACLAgent(t, t.Name(), TestACLConfig(t), catalogPolicy, catalogIdent)

	const rules = `
		service: {
			web: policy:                 "write"
			"web-sidecar-proxy": policy: "write"
		}
	`
	serviceWrite := escapeHatchTestAuthz(t, rules)
	meshWrite := escapeHatchTestAuthz(t, rules+`mesh: "write"`)

	proxy := &structs.NodeService{
		Kind:    structs.ServiceKindConnectProxy,
		ID:      "web-sidecar-proxy",
		Service: "web-sidecar-proxy",
		Port:    21000,
		Proxy: structs.ConnectProxyConfig{
			DestinationServiceName: "web",
			Config:                 map[string]interface{}{"protocol": "http"},
		},
	}
	require.NoError(t, a.vetServiceRegisterWithAuthorizer(serviceWrite, proxy))

	proxy.Proxy.Config["EnvoyPublicListenerJSON"] = "{}"
	err := a.vetServiceRegisterWithAuthorizer(serviceWrite, proxy)
	require.True(t, acl.IsErrPermissionDenied(err), "got %v", err)
	require.NoError(t, a.vetServiceRegisterWithAuthorizer(meshWrite, proxy))
}
