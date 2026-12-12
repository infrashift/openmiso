// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	testing "github.com/infrashift/openmiso/lib/testinf"
)

// TestServiceDefinition returns a ServiceDefinition for a typical service.
func TestServiceDefinition(t testing.T) *ServiceDefinition {
	return &ServiceDefinition{
		Name: "db",
		Port: 1234,
	}
}

// TestServiceDefinitionProxy returns a ServiceDefinition for a proxy.
func TestServiceDefinitionProxy(t testing.T) *ServiceDefinition {
	return &ServiceDefinition{
		Kind: ServiceKindConnectProxy,
		Name: "foo-proxy",
		Port: 1234,
		Proxy: &ConnectProxyConfig{
			DestinationServiceName: "db",
		},
	}
}
