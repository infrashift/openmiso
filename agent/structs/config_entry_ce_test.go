// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/internal/cueconfig"
)

// TestDecodeConfigEntry_CE checks that DecodeConfigEntry keeps each
// namespace. The state store checks that the namespace exists (ADR-0024).
func TestDecodeConfigEntry_CE(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		body string
		top  string
	}{
		{
			name: "top level snake case",
			body: `
				kind:      "terminating-gateway"
				name:      "terminating-gateway"
				namespace: "foo"
			`,
			top: "foo",
		},
		{
			name: "top level camel case",
			body: `
				Kind:      "terminating-gateway"
				Name:      "terminating-gateway"
				Namespace: "foo"
			`,
			top: "foo",
		},
		{
			name: "deep",
			body: `
				Kind:      "ingress-gateway"
				Name:      "ingress-web"
				Namespace: "blah"
				Listeners: [{
					Port:     8080
					Protocol: "http"
					Services: [{
						Name:      "web"
						Hosts:     ["test.example.com", "test2.example.com"]
						Namespace: "frontend"
					}]
				}]
			`,
			top: "blah",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := cueconfig.DecodeMap("config entry", tc.body)
			require.NoError(t, err)

			got, err := DecodeConfigEntry(raw)
			require.NoError(t, err)
			require.Equal(t, tc.top, got.GetEnterpriseMeta().NamespaceOrEmpty())
			if ingress, ok := got.(*IngressGatewayConfigEntry); ok {
				require.Equal(t, "frontend", ingress.Listeners[0].Services[0].NamespaceOrEmpty())
			}
		})
	}
}
