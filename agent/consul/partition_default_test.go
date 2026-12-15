// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
)

// TestRequestForDefaultPartition checks a request for the partition default
// with a token of p1. The server must not use p1 in place of default
// (ADR-0025 batch 7f).
func TestRequestForDefaultPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err)
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	token, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `service_prefix: "": policy: "read"`, &p1)
	require.NoError(t, err)

	chain := func(entMeta *acl.EnterpriseMeta) (*structs.DiscoveryChainResponse, error) {
		args := structs.DiscoveryChainRequest{Datacenter: "dc1", Name: "web", QueryOptions: structs.QueryOptions{Token: token.SecretID}}
		args.WithEnterpriseMeta(entMeta)
		var out structs.DiscoveryChainResponse
		callErr := msgpackrpc.CallWithCodec(codec, "DiscoveryChain.Get", &args, &out)
		return &out, callErr
	}
	out, err := chain(&acl.EnterpriseMeta{})
	require.NoError(t, err)
	require.Equal(t, "p1", out.Chain.Partition, "a request without a partition uses the partition of the token")
	_, err = chain(&acl.EnterpriseMeta{Partition: "default"})
	require.True(t, acl.IsErrPermissionDenied(err), "p1 cannot read the chain of default without an export: %v", err)

	var applied bool
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "ConfigEntry.Apply", &structs.ConfigEntryRequest{
		Datacenter: "dc1", Op: structs.ConfigEntryUpsert, WriteRequest: structs.WriteRequest{Token: root},
		Entry: &structs.ExportedServicesConfigEntry{
			Name:     "default",
			Services: []structs.ExportedService{{Name: "web", Consumers: []structs.ServiceConsumer{{Partition: "p1"}}}},
		},
	}, &applied))
	out, err = chain(&acl.EnterpriseMeta{Partition: "default", Namespace: "default"})
	require.NoError(t, err)
	require.Equal(t, "default", out.Chain.Partition)
}
