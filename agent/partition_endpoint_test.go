// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/serf/serf"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// testPartitionClient gives an API client of the agent a with the token
// root.
func testPartitionClient(t *testing.T, a *TestAgent) *api.Client {
	t.Helper()
	conf := api.DefaultConfig()
	conf.Address = a.HTTPAddr()
	conf.Token = "root"
	client, err := api.NewClient(conf)
	require.NoError(t, err)
	return client
}

// TestPartitionHTTP checks the partition endpoints and the partition
// parameter of the HTTP API (ADR-0025 batch 4b).
func TestPartitionHTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	client := testPartitionClient(t, a)
	ctx := context.Background()
	parts := client.Partitions()

	created, _, err := parts.Create(ctx, &api.Partition{Name: "Tenant-A", Description: "tenant a", DisableGossip: true}, nil)
	require.NoError(t, err)
	require.Equal(t, "tenant-a", created.Name)
	require.True(t, created.DisableGossip)

	updated, _, err := parts.Update(ctx, &api.Partition{Name: "tenant-a", Description: "changed"}, nil)
	require.NoError(t, err)
	require.Equal(t, "changed", updated.Description)
	require.False(t, updated.DisableGossip, "an update replaces each field")

	got, _, err := parts.Read(ctx, "tenant-a", nil)
	require.NoError(t, err)
	require.Equal(t, "changed", got.Description)
	missing, _, err := parts.Read(ctx, "missing", nil)
	require.NoError(t, err)
	require.Nil(t, missing)

	list, _, err := parts.List(ctx, nil)
	require.NoError(t, err)
	require.Len(t, list, 2)

	// The parameter and the header select the partition of a request.
	_, err = client.KV().Put(&api.KVPair{Key: "k", Value: []byte("tenant")}, &api.WriteOptions{Partition: "tenant-a"})
	require.NoError(t, err)
	_, err = client.KV().Put(&api.KVPair{Key: "k", Value: []byte("default")}, nil)
	require.NoError(t, err)
	pair, _, err := client.KV().Get("k", &api.QueryOptions{Partition: "tenant-a"})
	require.NoError(t, err)
	require.Equal(t, "tenant", string(pair.Value))
	pair, _, err = client.KV().Get("k", &api.QueryOptions{Partition: "default"})
	require.NoError(t, err)
	require.Equal(t, "default", string(pair.Value))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/kv/k", http.NoBody)
	req.Header.Set("X-Miso-Token", "root")
	req.Header.Set("X-Miso-Partition", "Tenant-A")
	resp := httptest.NewRecorder()
	a.srv.h.ServeHTTP(resp, req)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Contains(t, resp.Body.String(), "dGVuYW50", "the header selects tenant-a, and the value is base64 of tenant")

	_, _, err = client.KV().Get("k", &api.QueryOptions{Partition: "missing"})
	require.ErrorContains(t, err, acl.ErrPartitionNotFound.Error())
	_, _, err = client.KV().Get("k", &api.QueryOptions{Partition: "bad_name"})
	require.ErrorContains(t, err, "Invalid query parameter \"partition\"")

	// Each partition has its own peerings (ADR-0025 batch 7e).
	_, _, err = client.Peerings().GenerateToken(ctx, api.PeeringGenerateTokenRequest{PeerName: "east", Partition: "tenant-a"}, nil)
	require.NoError(t, err)
	for partition, want := range map[string]int{"tenant-a": 1, "default": 0, "*": 1} {
		peerings, _, listErr := client.Peerings().List(ctx, &api.QueryOptions{Partition: partition})
		require.NoError(t, listErr)
		require.Len(t, peerings, want, partition)
	}
	peering, _, err := client.Peerings().Read(ctx, "east", &api.QueryOptions{Partition: "tenant-a"})
	require.NoError(t, err)
	require.Equal(t, "tenant-a", peering.Partition)

	// The members of a partition come from its gossip pool.
	members := func(partition string) *httptest.ResponseRecorder {
		membersReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/agent/members?partition="+partition, http.NoBody)
		membersReq.Header.Set("X-Miso-Token", "root")
		rec := httptest.NewRecorder()
		a.srv.h.ServeHTTP(rec, membersReq)
		return rec
	}
	retry.Run(t, func(r *retry.R) {
		rec := members("tenant-a")
		require.Equal(r, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(r, rec.Body.String(), `"ap":"tenant-a"`)
	})
	_, _, err = parts.Create(ctx, &api.Partition{Name: "quiet", DisableGossip: true}, nil)
	require.NoError(t, err)
	require.Contains(t, members("quiet").Body.String(), "no gossip pool for the partition")

	_, err = parts.Delete(ctx, "tenant-a", nil)
	require.NoError(t, err)
	retry.Run(t, func(r *retry.R) {
		gone, _, readErr := parts.Read(ctx, "tenant-a", nil)
		require.NoError(r, readErr)
		require.Nil(r, gone, "the leader deletes the data of the partition, and then the partition")
	})
	_, err = parts.Delete(ctx, "default", nil)
	require.ErrorContains(t, err, "cannot delete the partition")
}

// TestHTTP_RequestForDefaultPartition checks a request for the partition
// default with a token of another partition. The request must not use the
// partition of the token (ADR-0025 batch 7f).
func TestHTTP_RequestForDefaultPartition(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	client := testPartitionClient(t, a)
	_, _, err := client.Partitions().Create(t.Context(), &api.Partition{Name: "p1"}, nil)
	require.NoError(t, err)
	inP1 := &api.WriteOptions{Partition: "p1"}
	_, _, err = client.Namespaces().Create(&api.Namespace{Name: "team-a", Partition: "p1"}, inP1)
	require.NoError(t, err)
	policy, _, err := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "kv", Partition: "p1", Rules: `key_prefix: "": policy: "write"`}, inP1)
	require.NoError(t, err)
	token, _, err := client.ACL().TokenCreate(&api.ACLToken{Partition: "p1", Policies: []*api.ACLLink{{ID: policy.ID}}}, inP1)
	require.NoError(t, err)

	for partition, value := range map[string]string{"p1": "in p1", "default": "in default"} {
		_, err = client.KV().Put(&api.KVPair{Key: "k", Value: []byte(value)}, &api.WriteOptions{Partition: partition})
		require.NoError(t, err)
	}
	pair, _, err := client.KV().Get("k", &api.QueryOptions{Token: token.SecretID})
	require.NoError(t, err)
	require.Equal(t, "in p1", string(pair.Value))
	for _, name := range []string{"default", "Default"} {
		_, _, err = client.KV().Get("k", &api.QueryOptions{Token: token.SecretID, Partition: name})
		require.ErrorContains(t, err, "Permission denied", name)
		_, err = client.KV().DeleteTree("", &api.WriteOptions{Token: token.SecretID, Partition: name})
		require.ErrorContains(t, err, "Permission denied", name)
	}
	pair, _, err = client.KV().Get("k", &api.QueryOptions{Partition: "p1"})
	require.NoError(t, err)
	require.NotNil(t, pair, "the delete in default does not change p1")
}

// TestAgentFilters_Tenancy checks the ACL filters of the local agent. The
// rules of a token apply only in its partition and its namespace (ADR-0025
// batch 8a).
func TestAgentFilters_Tenancy(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	client := testPartitionClient(t, a)
	_, _, err := client.Partitions().Create(t.Context(), &api.Partition{Name: "p1"}, nil)
	require.NoError(t, err)
	_, _, err = client.Namespaces().Create(&api.Namespace{Name: "team-a"}, nil)
	require.NoError(t, err)

	makeToken := func(partition, rules string) string {
		t.Helper()
		opts := &api.WriteOptions{Partition: partition}
		policy, _, createErr := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "filters", Partition: partition, Rules: rules}, opts)
		require.NoError(t, createErr)
		token, _, createErr := client.ACL().TokenCreate(&api.ACLToken{Partition: partition, Policies: []*api.ACLLink{{ID: policy.ID}}}, opts)
		require.NoError(t, createErr)
		return token.SecretID
	}
	rules := `node_prefix: "": policy: "read"
service_prefix: "": policy: "read"`
	inDefault, inP1 := makeToken("default", rules), makeToken("p1", rules)

	members := func(r require.TestingT, token, partition string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/agent/members?partition="+partition, nil)
		req.Header.Set("X-Miso-Token", token)
		resp := httptest.NewRecorder()
		a.srv.h.ServeHTTP(resp, req)
		require.Equal(r, http.StatusOK, resp.Code, resp.Body.String())
		var out []serf.Member
		require.NoError(r, json.Unmarshal(resp.Body.Bytes(), &out))
		return len(out)
	}
	retry.Run(t, func(r *retry.R) {
		// The server starts the pool of the partition after the write.
		require.Equal(r, 1, members(r, "root", "p1"))
	})
	require.Equal(t, 1, members(t, inP1, "p1"))
	require.Equal(t, 1, members(t, inDefault, "default"))
	require.Zero(t, members(t, inDefault, "p1"))
	require.Zero(t, members(t, inP1, "default"))

	require.NoError(t, client.Agent().ServiceRegister(&api.AgentServiceRegistration{Name: "web", Port: 80, Namespace: "team-a"}))
	inTeamA := &api.QueryOptions{Namespace: "team-a"}
	services, err := client.Agent().ServicesWithFilterOpts("", inTeamA)
	require.NoError(t, err)
	require.Len(t, services, 1)
	require.Equal(t, "team-a", services["web"].Namespace)
	inTeamA.Token = inDefault
	services, err = client.Agent().ServicesWithFilterOpts("", inTeamA)
	require.NoError(t, err)
	require.Empty(t, services, "the rules of the namespace default do not apply in team-a")
}

// TestHTTP_RequestForDefaultNamespace checks a request for the namespace
// default with a token of another namespace. The request must not use the
// namespace of the token. Batch 7f of ADR-0025 keeps the name default in the
// request, and this test shows it for the namespace.
func TestHTTP_RequestForDefaultNamespace(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, TestACLConfig(t))
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	client := testPartitionClient(t, a)
	_, _, err := client.Namespaces().Create(&api.Namespace{Name: "team-a"}, nil)
	require.NoError(t, err)
	inTeamA := &api.WriteOptions{Namespace: "team-a"}
	policy, _, err := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "kv", Namespace: "team-a", Rules: `key_prefix: "": policy: "write"`}, inTeamA)
	require.NoError(t, err)
	token, _, err := client.ACL().TokenCreate(&api.ACLToken{Namespace: "team-a", Policies: []*api.ACLLink{{ID: policy.ID}}}, inTeamA)
	require.NoError(t, err)

	for ns, value := range map[string]string{"team-a": "in team-a", "default": "in default"} {
		_, err = client.KV().Put(&api.KVPair{Key: "k", Value: []byte(value)}, &api.WriteOptions{Namespace: ns})
		require.NoError(t, err)
	}
	pair, _, err := client.KV().Get("k", &api.QueryOptions{Token: token.SecretID})
	require.NoError(t, err)
	require.Equal(t, "in team-a", string(pair.Value))
	for _, name := range []string{"default", "Default"} {
		_, _, err = client.KV().Get("k", &api.QueryOptions{Token: token.SecretID, Namespace: name})
		require.ErrorContains(t, err, "Permission denied", name)
		_, err = client.KV().DeleteTree("", &api.WriteOptions{Token: token.SecretID, Namespace: name})
		require.ErrorContains(t, err, "Permission denied", name)
	}
	pair, _, err = client.KV().Get("k", &api.QueryOptions{Namespace: "team-a"})
	require.NoError(t, err)
	require.NotNil(t, pair, "the delete in default does not change team-a")
}
