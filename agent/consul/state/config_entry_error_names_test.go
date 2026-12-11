// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestStore_ConfigEntry_ErrorsNameTheEntry checks the protocol errors of a
// config entry write. They name the gateway or the router that uses the
// service, and say how to fix the conflict.
func TestStore_ConfigEntry_ErrorsNameTheEntry(t *testing.T) {
	t.Run("ingress gateway listener", func(t *testing.T) {
		s := testConfigStateStore(t)
		require.NoError(t, s.EnsureConfigEntry(1, &structs.ServiceConfigEntry{
			Kind:     structs.ServiceDefaults,
			Name:     "web",
			Protocol: "http",
		}))
		require.NoError(t, s.EnsureConfigEntry(2, &structs.IngressGatewayConfigEntry{
			Kind: structs.IngressGateway,
			Name: "ingress-web",
			Listeners: []structs.IngressListener{{
				Port:     8080,
				Protocol: "http",
				Services: []structs.IngressService{{Name: "web"}},
			}},
		}))

		err := s.EnsureConfigEntry(3, &structs.ServiceConfigEntry{
			Kind:     structs.ServiceDefaults,
			Name:     "web",
			Protocol: "tcp",
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), `of ingress gateway "ingress-web" on port 8080`)
		require.Contains(t, err.Error(), "Set the same protocol")
	})

	t.Run("splitter on a tcp service", func(t *testing.T) {
		s := testConfigStateStore(t)
		err := s.EnsureConfigEntry(1, &structs.ServiceSplitterConfigEntry{
			Kind:   structs.ServiceSplitter,
			Name:   "web",
			Splits: []structs.ServiceSplit{{Weight: 100, Service: "web"}},
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), `The service-splitter "web" needs the protocol http, http2 or grpc`)
	})
}
