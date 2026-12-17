// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	msgpackrpc "github.com/infrashift/openmiso/internal/msgpackrpc"
	"github.com/infrashift/openmiso/testrpc"
)

// TestACL_GlobalPoliciesReadHealthInNamespace reads the healthy instances of
// a service in team-a with the two global policies. A health result has a
// node, and the nodes are not in a namespace. So the top-level node rules of
// the policies must apply (ADR-0024).
func TestACL_GlobalPoliciesReadHealthInNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	_, srv, codec := testACLServerWithConfig(t, nil, false)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	testrpc.WaitForLeader(t, srv.RPC, "dc1")
	root := TestDefaultInitialManagementToken

	_, err := testNamespaceApply(codec, root, structs.NamespaceOpUpsert, &structs.Namespace{Name: "team-a"})
	require.NoError(t, err)
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	var ignored struct{}
	require.NoError(t, msgpackrpc.CallWithCodec(codec, "Catalog.Register", &structs.RegisterRequest{
		Datacenter: "dc1", Node: "node1", Address: "198.18.0.1",
		Service:      &structs.NodeService{ID: "web", Service: "web", Port: 80, EnterpriseMeta: teamA},
		WriteRequest: structs.WriteRequest{Token: root},
	}, &ignored))

	readOnly, err := upsertTestToken(codec, root, "dc1", func(token *structs.ACLToken) {
		token.Policies = []structs.ACLTokenPolicyLink{{ID: structs.ACLPolicyGlobalReadOnlyID}}
	})
	require.NoError(t, err)
	for name, secret := range map[string]string{"global-management": root, "global-read-only": readOnly.SecretID} {
		t.Run(name, func(t *testing.T) {
			var out structs.IndexedCheckServiceNodes
			require.NoError(t, msgpackrpc.CallWithCodec(codec, "Health.ServiceNodes", &structs.ServiceSpecificRequest{
				Datacenter: "dc1", ServiceName: "web", EnterpriseMeta: teamA,
				QueryOptions: structs.QueryOptions{Token: secret},
			}, &out))
			require.Len(t, out.Nodes, 1)
			require.False(t, out.ResultsFilteredByACLs)
		})
	}
}
