// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
	agenttoken "github.com/infrashift/openmiso/agent/token"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

func TestDNS_ParseLocality_Partitions(t *testing.T) {
	t.Parallel()
	type want struct {
		ok                   bool
		namespace, partition string
		datacenter           string
	}
	cases := map[string]struct {
		labels []string
		want   want
	}{
		"partition":              {[]string{"p1", "ap"}, want{ok: true, namespace: "default", partition: "p1"}},
		"ns before ap":           {[]string{"team-a", "ns", "p1", "ap", "dc2", "dc"}, want{ok: true, namespace: "team-a", partition: "p1", datacenter: "dc2"}},
		"ap before ns":           {[]string{"p1", "ap", "team-a", "ns"}, want{ok: true, namespace: "team-a", partition: "p1"}},
		"uppercase partition":    {[]string{"P1", "ap"}, want{ok: true, namespace: "default", partition: "p1"}},
		"default partition":      {[]string{"Default", "ap"}, want{ok: true, namespace: "default", partition: "default"}},
		"wildcard partition":     {[]string{"*", "ap"}, want{}},
		"bad partition":          {[]string{"-p1", "ap"}, want{}},
		"partition two times":    {[]string{"p1", "ap", "p2", "ap"}, want{}},
		"partition and peer":     {[]string{"p1", "ap", "east", "peer"}, want{ok: true, namespace: "default", partition: "p1"}},
		"agent partition stays":  {[]string{"team-a", "dc2"}, want{ok: true, namespace: "team-a", partition: "p9"}},
		"agent partition change": {[]string{"default", "ap"}, want{ok: true, namespace: "default", partition: "default"}},
	}
	d := &DNSServer{defaultEnterpriseMeta: acl.NewEnterpriseMetaWithPartition("p9", "")}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := d.parseLocality(tc.labels, nil)
			require.Equal(t, tc.want.ok, ok)
			if !ok {
				return
			}
			require.Equal(t, tc.want.namespace, got.NamespaceOrDefault())
			require.Equal(t, tc.want.partition, got.PartitionOrDefault())
			require.Equal(t, tc.want.datacenter, got.datacenter)
		})
	}
}

func TestDNS_CanonicalNames_Partitions(t *testing.T) {
	t.Parallel()
	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	require.Equal(t, "web.service.dc1.miso", serviceCanonicalDNSName("web", "dc1", "miso", nil))
	require.Equal(t, "web.service.default.ns.p1.ap.dc1.dc.miso", serviceCanonicalDNSName("web", "dc1", "miso", &p1))
	lookup := serviceLookup{Datacenter: "dc1", EnterpriseMeta: p1}
	require.Equal(t, "n1.node.p1.ap.dc1.dc.miso", nodeCanonicalDNSName(&lookup, "n1", "miso"))
	lookup.EnterpriseMeta = acl.EnterpriseMeta{}
	require.Equal(t, "n1.node.dc1.miso", nodeCanonicalDNSName(&lookup, "n1", "miso"))
}

// TestDNS_DefaultPartition_OtherToken checks a query with the DNS token of
// p1. The label default.ap, or no label, gives the partition default
// (ADR-0025 batch 7f).
func TestDNS_DefaultPartition_OtherToken(t *testing.T) {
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
	rules := `service_prefix: "": policy: "read"
node_prefix: "": policy: "read"`
	policy, _, err := client.ACL().PolicyCreate(&api.ACLPolicy{Name: "dns", Partition: "p1", Rules: rules}, inP1)
	require.NoError(t, err)
	token, _, err := client.ACL().TokenCreate(&api.ACLToken{Partition: "p1", Policies: []*api.ACLLink{{ID: policy.ID}}}, inP1)
	require.NoError(t, err)
	_, err = client.Catalog().Register(&api.CatalogRegistration{
		Node: "node-p1", Address: "198.18.0.30", Partition: "p1",
		Service: &api.AgentService{Service: "web", Port: 80, Partition: "p1"},
	}, inP1)
	require.NoError(t, err)
	a.tokens.UpdateUserToken(token.SecretID, agenttoken.TokenSourceAPI)

	for question, want := range map[string]int{
		"web.service.p1.ap.miso.": 1, "web.service.default.ap.miso.": 0, "web.service.miso.": 0,
	} {
		m := new(dns.Msg)
		m.SetQuestion(question, dns.TypeA)
		in, _, err := new(dns.Client).Exchange(m, a.DNSAddr())
		require.NoError(t, err, question)
		require.Len(t, in.Answer, want, question)
	}
}

// TestDNS_Partitions resolves a service and a node of a partition with the
// .ap labels of ADR-0025.
func TestDNS_Partitions(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, "")
	t.Cleanup(func() {
		if err := a.Shutdown(); err != nil {
			t.Logf("failed to stop the agent: %v", err)
		}
	})
	testrpc.WaitForLeader(t, a.RPC, "dc1")
	server, ok := a.delegate.(*consul.Server)
	require.True(t, ok)
	// A service gets its virtual IP only when it registers after this key.
	retry.Run(t, func(r *retry.R) {
		_, entry, err := server.FSM().State().SystemMetadataGet(nil, structs.SystemMetadataVirtualIPsEnabled)
		require.NoError(r, err)
		require.NotNil(r, entry)
	})
	var created structs.Partition
	upsert := structs.PartitionApplyRequest{Datacenter: "dc1", Op: structs.PartitionOpUpsert, Partition: structs.Partition{Name: "p1"}}
	require.NoError(t, a.RPC(t.Context(), "Partition.Apply", &upsert, &created))

	ns := structs.NamespaceApplyRequest{Datacenter: "dc1", Op: structs.NamespaceOpUpsert, Namespace: structs.Namespace{Name: "team-a", Partition: "p1"}}
	var createdNS structs.Namespace
	require.NoError(t, a.RPC(t.Context(), "Namespace.Apply", &ns, &createdNS))

	p1 := acl.NewEnterpriseMetaWithPartition("p1", "")
	p1TeamA := acl.NewEnterpriseMetaWithPartition("p1", "team-a")
	regs := []*structs.RegisterRequest{
		{
			Datacenter: "dc1", Node: "node-default", Address: "198.18.0.20",
			Service: &structs.NodeService{Service: "web", Port: 80},
		},
		{
			Datacenter: "dc1", Node: "node-p1", Address: "198.18.0.30", EnterpriseMeta: p1,
			Service: &structs.NodeService{Service: "web", Port: 80, EnterpriseMeta: p1},
		},
		{
			Datacenter: "dc1", Node: "node-p1", Address: "198.18.0.30", EnterpriseMeta: p1,
			Service: &structs.NodeService{
				Kind: structs.ServiceKindConnectProxy, Service: "web-proxy", Port: 21000,
				Proxy: structs.ConnectProxyConfig{DestinationServiceName: "web"}, EnterpriseMeta: p1,
			},
		},
		{
			Datacenter: "dc1", Node: "node-p1", Address: "198.18.0.30", EnterpriseMeta: p1,
			Service: &structs.NodeService{Service: "api", Port: 81, EnterpriseMeta: p1TeamA},
		},
	}
	for _, reg := range regs {
		var out struct{}
		require.NoError(t, a.RPC(t.Context(), "Catalog.Register", reg, &out))
	}

	for question, expect := range map[string][]string{
		"web.service.miso.":                        {"198.18.0.20"},
		"web.service.default.ap.miso.":             {"198.18.0.20"},
		"web.service.p1.ap.miso.":                  {"198.18.0.30"},
		"web.service.default.ns.p1.ap.dc1.dc.miso": {"198.18.0.30"},
		"node-p1.node.p1.ap.miso.":                 {"198.18.0.30"},
		"node-p1.node.p1.ap.dc1.dc.miso.":          {"198.18.0.30"},
		"node-p1.node.miso.":                       {},
		"node-default.node.p1.ap.miso.":            {},
		"web.service.nope.ap.miso.":                {},
		"web.service.p1.ap.dc1.dc.miso.":           {"198.18.0.30"},
		"api.service.team-a.ns.p1.ap.miso.":        {"198.18.0.30"},
		"api.service.p1.ap.team-a.ns.miso.":        {"198.18.0.30"},
		"api.service.team-a.ns.miso.":              {},
		"api.service.p1.ap.miso.":                  {},
		"web.connect.p1.ap.miso.":                  {"198.18.0.30"},
		"web.connect.default.ap.miso.":             {},
	} {
		t.Run(question, func(t *testing.T) {
			require.ElementsMatch(t, expect, dnsAnswerA(t, a, dns.Fqdn(question)))
		})
	}

	t.Run("virtual", func(t *testing.T) {
		retry.Run(t, func(r *retry.R) {
			require.Len(r, dnsAnswerA(r, a, "web.virtual.p1.ap.miso."), 1)
		})
		require.Empty(t, dnsAnswerA(t, a, "web.virtual.default.ap.miso."))
	})

	t.Run("SRV target", func(t *testing.T) {
		m := new(dns.Msg)
		m.SetQuestion("web.service.p1.ap.miso.", dns.TypeSRV)
		in, _, err := new(dns.Client).Exchange(m, a.DNSAddr())
		require.NoError(t, err)
		require.Len(t, in.Answer, 1)
		srv, ok := in.Answer[0].(*dns.SRV)
		require.True(t, ok)
		require.Equal(t, "node-p1.node.p1.ap.dc1.dc.miso.", srv.Target)
	})
}
