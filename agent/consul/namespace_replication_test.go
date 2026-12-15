// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	tokenStore "github.com/infrashift/openmiso/agent/token"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestNamespaceReplication copies a namespace and an ACL policy in it to a
// secondary datacenter. A delete in the primary datacenter then deletes
// the namespace in the secondary datacenter (ADR-0024).
func TestNamespaceReplication(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, s1 := testServerWithConfig(t, func(c *Config) {
		c.PrimaryDatacenter = "dc1"
		c.ACLsEnabled = true
		c.ACLInitialManagementToken = "root"
	})
	t.Cleanup(func() { require.NoError(t, s1.Shutdown()) })
	testrpc.WaitForLeader(t, s1.RPC, "dc1")

	_, s2 := testServerWithConfig(t, func(c *Config) {
		c.Datacenter = "dc2"
		c.PrimaryDatacenter = "dc1"
		c.ACLsEnabled = true
		c.ACLReplicationRate = 100
		c.ACLReplicationBurst = 100
		c.ACLReplicationApplyLimit = 1000000
		c.ConfigReplicationRate = 100
		c.ConfigReplicationBurst = 100
		c.ConfigReplicationApplyLimit = 1000000
	})
	s2.tokens.UpdateReplicationToken("root", tokenStore.TokenSourceConfig)
	t.Cleanup(func() { require.NoError(t, s2.Shutdown()) })
	testrpc.WaitForLeader(t, s2.RPC, "dc2")
	joinWAN(t, s2, s1)
	testrpc.WaitForLeader(t, s1.RPC, "dc2", testrpc.WithToken("root"))

	apply := structs.NamespaceApplyRequest{
		Datacenter: "dc1", Op: structs.NamespaceOpUpsert,
		Namespace:    structs.Namespace{Name: "team-a", Description: "team a"},
		WriteRequest: structs.WriteRequest{Token: "root"},
	}
	var out structs.Namespace
	require.NoError(t, s1.RPC(context.Background(), "Namespace.Apply", &apply, &out))

	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	policy := structs.ACLPolicySetRequest{
		Datacenter:   "dc1",
		Policy:       structs.ACLPolicy{Name: "team-a-read", Rules: `key_prefix: "": policy: "read"`, EnterpriseMeta: teamA},
		WriteRequest: structs.WriteRequest{Token: "root"},
	}
	var outPolicy structs.ACLPolicy
	require.NoError(t, s1.RPC(context.Background(), "ACL.PolicySet", &policy, &outPolicy))

	retry.Run(t, func(r *retry.R) {
		_, ns, err := s2.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, err)
		require.NotNil(r, ns)
		require.Equal(r, "team a", ns.Description)
		_, p, err := s2.fsm.State().ACLPolicyGetByID(nil, outPolicy.ID, &teamA)
		require.NoError(r, err)
		require.NotNil(r, p, "the ACL replication copies each namespace")
	})

	// The delete in dc2 can wait for one retry of the delete routine (10
	// seconds) and for the ACL replication.
	apply.Op = structs.NamespaceOpDelete
	require.NoError(t, s1.RPC(context.Background(), "Namespace.Apply", &apply, &out))
	retry.RunWith(&retry.Timer{Timeout: 20 * time.Second, Wait: 100 * time.Millisecond}, t, func(r *retry.R) {
		_, ns, err := s2.fsm.State().NamespaceGet(nil, "", "team-a")
		require.NoError(r, err)
		require.Nil(r, ns)
	})
}
