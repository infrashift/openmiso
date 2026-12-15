// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package connect

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpiffeIDServiceURI(t *testing.T) {
	t.Run("default partition; default namespace", func(t *testing.T) {
		svc := &SpiffeIDService{
			Host:       "1234.miso",
			Datacenter: "dc1",
			Service:    "web",
		}
		require.Equal(t, "spiffe://1234.miso/ns/default/dc/dc1/svc/web", svc.URI().String())
	})

	t.Run("the URI keeps the namespace (ADR-0024)", func(t *testing.T) {
		svc := &SpiffeIDService{
			Host:       "1234.miso",
			Namespace:  "other",
			Datacenter: "dc1",
			Service:    "web",
		}
		require.Equal(t, "spiffe://1234.miso/ns/other/dc/dc1/svc/web", svc.URI().String())
		require.Equal(t, "other", svc.GetEnterpriseMeta().NamespaceOrDefault())
	})

	t.Run("the URI keeps the partition (ADR-0025)", func(t *testing.T) {
		svc := &SpiffeIDService{
			Host:       "1234.miso",
			Partition:  "foobar",
			Namespace:  "other",
			Datacenter: "dc1",
			Service:    "web",
		}
		require.Equal(t, "spiffe://1234.miso/ap/foobar/ns/other/dc/dc1/svc/web", svc.URI().String())
		require.Equal(t, "foobar", svc.GetEnterpriseMeta().PartitionOrDefault())
		require.Equal(t, "other", svc.GetEnterpriseMeta().NamespaceOrDefault())
	})
}
