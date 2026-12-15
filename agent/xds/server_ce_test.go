// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestParseEnterpriseMeta checks the partition and the namespace of a proxy
// from the metadata of its Envoy node (ADR-0025 batch 7d-1).
func TestParseEnterpriseMeta(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		metadata      map[string]interface{}
		partition, ns string
	}{
		"no metadata": {nil, "default", "default"},
		"default":     {map[string]interface{}{"partition": "default", "namespace": "default"}, "default", "default"},
		"namespace":   {map[string]interface{}{"namespace": "team-a"}, "default", "team-a"},
		"partition":   {map[string]interface{}{"partition": "P1"}, "p1", "default"},
		"both":        {map[string]interface{}{"partition": "p1", "namespace": "team-a"}, "p1", "team-a"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			metadata, err := structpb.NewStruct(tc.metadata)
			require.NoError(t, err)
			got := parseEnterpriseMeta(&envoy_core_v3.Node{Metadata: metadata})
			require.Equal(t, tc.partition, got.PartitionOrDefault())
			require.Equal(t, tc.ns, got.NamespaceOrDefault())
		})
	}
	require.Equal(t, "default", parseEnterpriseMeta(nil).PartitionOrDefault())
}
