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

// TestIntention_Partitions checks the intention endpoints with a source and
// a destination in different partitions (ADR-0025 batch 7d-2).
func TestIntention_Partitions(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	codec := testPartitionServer(t)
	root := TestDefaultInitialManagementToken
	tokens := make(map[string]string)
	for _, name := range []string{"p1", "p2"} {
		_, err := testPartitionApply(codec, root, structs.PartitionOpUpsert, &structs.Partition{Name: name})
		require.NoError(t, err)
		meta := acl.NewEnterpriseMetaWithPartition(name, "")
		token, err := upsertTestTokenWithPolicyRulesInEntMeta(codec, root, "dc1", `service_prefix: "": {policy: "write", intentions: "write"}`, &meta)
		require.NoError(t, err)
		tokens[name] = token.SecretID
	}
	apply := func(token string, op structs.IntentionOp, ixn *structs.Intention) error {
		args := structs.IntentionRequest{Datacenter: "dc1", Op: op, Intention: ixn, WriteRequest: structs.WriteRequest{Token: token}}
		var reply string
		return msgpackrpc.CallWithCodec(codec, "Intention.Apply", &args, &reply)
	}
	allow := func(srcPartition, src, dstPartition, dst string) *structs.Intention {
		return &structs.Intention{
			SourcePartition: srcPartition, SourceName: src, SourceType: structs.IntentionSourceConsul,
			DestinationPartition: dstPartition, DestinationName: dst, Action: structs.IntentionActionAllow,
		}
	}
	allowed := func(srcPartition, src, dstPartition, dst string) bool {
		t.Helper()
		args := structs.IntentionQueryRequest{
			Datacenter: "dc1",
			Check: &structs.IntentionQueryCheck{
				SourcePartition: srcPartition, SourceNS: "default", SourceName: src, SourceType: structs.IntentionSourceConsul,
				DestinationPartition: dstPartition, DestinationNS: "default", DestinationName: dst,
			},
			QueryOptions: structs.QueryOptions{Token: root},
		}
		var reply structs.IntentionQueryCheckResponse
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Intention.Check", &args, &reply))
		return reply.Allowed
	}

	// The token gives its own partition to an intention without one.
	require.NoError(t, apply(tokens["p1"], structs.IntentionOpUpsert, allow("", "web", "", "db")))
	require.NoError(t, apply(tokens["p1"], structs.IntentionOpUpsert, allow("default", "api", "", "db")))
	// This write normalizes the entry of p1/db again.
	require.NoError(t, apply(tokens["p1"], structs.IntentionOpUpsert, allow("p2", "job", "p1", "db")))

	err := apply(tokens["p2"], structs.IntentionOpUpsert, allow("p2", "web", "p1", "db"))
	require.True(t, acl.IsErrPermissionDenied(err), "a token of the source cannot write the intentions of p1: %v", err)
	require.ErrorContains(t, apply(root, structs.IntentionOpUpsert, allow("*", "web", "p1", "db")), "invalid source partition")
	require.ErrorContains(t, apply(root, structs.IntentionOpUpsert, allow("", "web", "p9", "db")), "p9", "the destination partition must exist")
	require.ErrorContains(t, apply(root, structs.IntentionOpCreate, allow("", "web", "p1", "db")), "can only be in the default partition")

	for _, tc := range []struct {
		srcPartition, src, dstPartition string
		want                            bool
	}{
		{"p1", "web", "p1", true},
		{"default", "web", "p1", false},
		{"p2", "web", "p1", false},
		{"default", "api", "p1", true},
		{"p1", "api", "p1", false},
		{"p2", "job", "p1", true},
		{"p1", "web", "default", false},
		{"default", "api", "default", false},
	} {
		require.Equal(t, tc.want, allowed(tc.srcPartition, tc.src, tc.dstPartition, "db"), tc)
	}

	list := func(token, partition string) []string {
		t.Helper()
		args := structs.IntentionListRequest{
			Datacenter: "dc1", EnterpriseMeta: *structs.WildcardEnterpriseMetaInPartition(partition),
			QueryOptions: structs.QueryOptions{Token: token},
		}
		var reply structs.IndexedIntentions
		require.NoError(t, msgpackrpc.CallWithCodec(codec, "Intention.List", &args, &reply))
		out := make([]string, 0, len(reply.Intentions))
		for _, ixn := range reply.Intentions {
			out = append(out, ixn.SourcePartition+"/"+ixn.SourceName+" => "+ixn.DestinationPartition+"/"+ixn.DestinationName)
		}
		return out
	}
	require.ElementsMatch(t, []string{"p1/web => p1/db", "default/api => p1/db", "p2/job => p1/db"}, list(tokens["p1"], "p1"))
	require.Empty(t, list(root, "default"))
	require.Equal(t, []string{"p2/job => p1/db"}, list(tokens["p2"], "p1"), "a token can read the intentions with its service as the source")

	require.NoError(t, apply(tokens["p1"], structs.IntentionOpDelete, allow("default", "api", "p1", "db")))
	require.False(t, allowed("default", "api", "p1", "db"))
	require.True(t, allowed("p1", "web", "p1", "db"))
}
