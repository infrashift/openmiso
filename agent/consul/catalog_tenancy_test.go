// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/types"
)

// TestCatalogRegister_StoredObjects checks that a register request needs
// write access to the stored objects that it replaces, in each partition and
// each namespace (ADR-0025 batch 8a).
func TestCatalogRegister_StoredObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f := newIsolationFixture(t)
	_, err := testPartitionApply(f.codec, f.root, structs.PartitionOpUpsert, &structs.Partition{Name: "p1"})
	require.NoError(t, err)
	const nodeID = types.NodeID("5f4bd2cd-7ef4-4f1b-a1f7-cf1a5e2b3f10")

	register := func(token string, req *structs.RegisterRequest) error {
		req.Datacenter, req.Address = "dc1", "198.18.0.1"
		req.Token = token
		var ignored struct{}
		return f.call("Catalog.Register", req, &ignored)
	}
	for name, entMeta := range map[string]acl.EnterpriseMeta{
		"default":   {},
		"partition": {Partition: "p1"},
		"namespace": {Namespace: "team-a"},
	} {
		t.Run(name, func(t *testing.T) {
			node := structs.NodeEnterpriseMetaInPartition(entMeta.Partition)
			require.NoError(t, register(f.root, &structs.RegisterRequest{
				ID: nodeID, Node: "owned-" + name, EnterpriseMeta: *node,
				Service: &structs.NodeService{ID: "web", Service: "web", EnterpriseMeta: entMeta},
			}))
			// The token can write the service api, but not the service web.
			token, err := upsertTestTokenWithPolicyRulesInEntMeta(f.codec, f.root, "dc1", `service: "api": policy: "write"`, &entMeta)
			require.NoError(t, err)
			err = register(token.SecretID, &structs.RegisterRequest{
				Node: "owned-" + name, SkipNodeUpdate: true, EnterpriseMeta: *node,
				Service: &structs.NodeService{ID: "web", Service: "api", EnterpriseMeta: entMeta},
			})
			require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "the token cannot replace the service web")
			require.NoError(t, register(token.SecretID, &structs.RegisterRequest{
				Node: "owned-" + name, SkipNodeUpdate: true, EnterpriseMeta: *node,
				Service: &structs.NodeService{ID: "api", Service: "api", EnterpriseMeta: entMeta},
			}), "the token can register its own service")

			// The token can write the node new, but not the stored node with
			// the same ID.
			token, err = upsertTestTokenWithPolicyRulesInEntMeta(f.codec, f.root, "dc1", `node: "new": policy: "write"`, node)
			require.NoError(t, err)
			err = register(token.SecretID, &structs.RegisterRequest{ID: nodeID, Node: "new", EnterpriseMeta: *node})
			require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "the token cannot take the ID of the stored node")
		})
	}

	t.Run("check of a service in another namespace", func(t *testing.T) {
		teamB := structs.NewEnterpriseMetaInDefaultPartition("team-b")
		require.NoError(t, register(f.root, &structs.RegisterRequest{
			Node: "shared", Service: &structs.NodeService{ID: "web", Service: "web", EnterpriseMeta: teamB},
		}))
		teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
		err := register(f.teamA, &structs.RegisterRequest{
			Node: "shared", SkipNodeUpdate: true,
			Service: &structs.NodeService{ID: "web", Service: "web", EnterpriseMeta: teamA},
			Check:   &structs.HealthCheck{CheckID: "c", ServiceID: "web", Status: "critical", EnterpriseMeta: teamB},
		})
		require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "a team-a token cannot write a check of team-b")
	})
}

// TestCatalogDeregister_NodeIdentityInNamespace checks that the node identity
// of an agent can deregister a service of its node in a namespace. The agent
// uses its own token when the token of the service is gone. Before the fix,
// the top-level node rule did not apply outside default, and the service
// stayed in the catalog.
func TestCatalogDeregister_NodeIdentityInNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f := newIsolationFixture(t)
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	var ignored struct{}
	for _, id := range []string{"web", "api"} {
		reg := &structs.RegisterRequest{
			Datacenter: "dc1", Node: "node1", Address: "198.18.0.1",
			Service: &structs.NodeService{ID: id, Service: id, EnterpriseMeta: teamA},
		}
		reg.Token = f.root
		require.NoError(t, f.call("Catalog.Register", reg, &ignored))
	}
	nodeToken := func(node string) string {
		token, err := upsertTestToken(f.codec, f.root, "dc1", func(token *structs.ACLToken) {
			token.NodeIdentities = []*structs.ACLNodeIdentity{{NodeName: node, Datacenter: "dc1"}}
		})
		require.NoError(t, err)
		return token.SecretID
	}
	deregister := func(token, serviceID string) error {
		req := &structs.DeregisterRequest{Datacenter: "dc1", Node: "node1", ServiceID: serviceID, EnterpriseMeta: teamA}
		req.Token = token
		return f.call("Catalog.Deregister", req, &ignored)
	}

	err := deregister(nodeToken("node2"), "api")
	require.ErrorContains(t, err, acl.ErrPermissionDenied.Error(), "the identity of another node cannot deregister the service")
	require.NoError(t, deregister(nodeToken("node1"), "web"))

	_, services, err := f.srv.fsm.State().NodeServices(nil, "node1", &teamA, "")
	require.NoError(t, err)
	require.NotNil(t, services)
	require.NotContains(t, services.Services, "web")
	require.Contains(t, services.Services, "api")
}
