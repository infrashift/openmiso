// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discoverychain

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// compilePartitionChain compiles the chain of main in the default partition.
func compilePartitionChain(t *testing.T, resolver *structs.ServiceResolverConfigEntry) *structs.CompiledDiscoveryChain {
	t.Helper()
	entries := newEntries()
	entries.AddResolvers(resolver)
	chain, err := Compile(CompileRequest{
		ServiceName:           "main",
		EvaluateInNamespace:   "default",
		EvaluateInPartition:   "default",
		EvaluateInDatacenter:  "dc1",
		EvaluateInTrustDomain: "trustdomain.miso",
		Entries:               entries,
	})
	require.NoError(t, err)
	return chain
}

// TestCompile_RedirectToPartition checks that a redirect to another
// partition gives a target in that partition (ADR-0025 step 7).
func TestCompile_RedirectToPartition(t *testing.T) {
	t.Parallel()
	chain := compilePartitionChain(t, &structs.ServiceResolverConfigEntry{
		Kind:     structs.ServiceResolver,
		Name:     "main",
		Redirect: &structs.ServiceResolverRedirect{Service: "other", Partition: "p2"},
	})
	require.Len(t, chain.Targets, 1)
	for id, target := range chain.Targets {
		require.Equal(t, "other", target.Service)
		require.Equal(t, "p2", target.Partition)
		require.Equal(t, "other.default.p2.dc1", id)
		require.Equal(t, "other.default.p2.dc1.internal-v1.trustdomain.miso", target.SNI)
	}
}

// TestCompile_FailoverToPartition checks that a failover target in another
// partition keeps its partition (ADR-0025 step 7).
func TestCompile_FailoverToPartition(t *testing.T) {
	t.Parallel()
	chain := compilePartitionChain(t, &structs.ServiceResolverConfigEntry{
		Kind: structs.ServiceResolver,
		Name: "main",
		Failover: map[string]structs.ServiceResolverFailover{
			"*": {Targets: []structs.ServiceResolverFailoverTarget{{Partition: "p2"}}},
		},
	})
	require.Contains(t, chain.Targets, "main.default.default.dc1")
	require.Contains(t, chain.Targets, "main.default.p2.dc1")
	require.Equal(t, "p2", chain.Targets["main.default.p2.dc1"].Partition)
}
