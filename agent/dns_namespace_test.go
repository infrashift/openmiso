// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/sdk/testutil/retry"
	"github.com/infrashift/openmiso/testrpc"
)

// TestDNS_ParseLocality_Namespaces checks each locality form of ADR-0024.
func TestDNS_ParseLocality_Namespaces(t *testing.T) {
	t.Parallel()
	type want struct {
		ok                         bool
		namespace                  string
		datacenter, peer, peerOrDC string
	}
	cases := map[string]struct {
		labels []string
		want   want
	}{
		"none":                {nil, want{ok: true, namespace: "default"}},
		"datacenter":          {[]string{"dc2"}, want{ok: true, namespace: "default", peerOrDC: "dc2"}},
		"namespace and dc":    {[]string{"team-a", "dc2"}, want{ok: true, namespace: "team-a", peerOrDC: "dc2"}},
		"ns label":            {[]string{"team-a", "ns"}, want{ok: true, namespace: "team-a"}},
		"ns and dc labels":    {[]string{"team-a", "ns", "dc2", "dc"}, want{ok: true, namespace: "team-a", datacenter: "dc2"}},
		"ns and peer labels":  {[]string{"team-a", "ns", "east", "peer"}, want{ok: true, namespace: "team-a", peer: "east"}},
		"ns, ap and dc":       {[]string{"team-a", "ns", "default", "ap", "dc2", "dc"}, want{ok: true, namespace: "team-a", datacenter: "dc2"}},
		"dc label":            {[]string{"dc2", "dc"}, want{ok: true, namespace: "default", datacenter: "dc2"}},
		"other partition":     {[]string{"team-a", "ns", "other", "ap"}, want{ok: true, namespace: "team-a"}},
		"bad namespace":       {[]string{"team_a", "ns"}, want{}},
		"bad unlabeled ns":    {[]string{"-team", "dc2"}, want{}},
		"wildcard namespace":  {[]string{"*", "ns"}, want{}},
		"key two times":       {[]string{"a", "ns", "b", "ns"}, want{}},
		"dc and peer":         {[]string{"dc2", "dc", "east", "peer"}, want{}},
		"unknown key":         {[]string{"a", "ns", "b", "zone"}, want{}},
		"odd number":          {[]string{"a", "b", "c"}, want{}},
		"too many labels":     {[]string{"a", "ns", "default", "ap", "dc2", "dc", "x", "y"}, want{}},
		"unlabeled key in ns": {[]string{"team-a", "peer"}, want{ok: true, namespace: "default", peer: "team-a"}},
	}
	d := &DNSServer{}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, ok := d.parseLocality(tc.labels, nil)
			require.Equal(t, tc.want.ok, ok)
			if !ok {
				return
			}
			require.Equal(t, tc.want.namespace, got.NamespaceOrDefault())
			require.Equal(t, tc.want.datacenter, got.datacenter)
			require.Equal(t, tc.want.peer, got.peer)
			require.Equal(t, tc.want.peerOrDC, got.peerOrDatacenter)
		})
	}
}

func TestDNS_ServiceCanonicalDNSName_Namespace(t *testing.T) {
	t.Parallel()
	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	require.Equal(t, "web.service.team-a.ns.dc1.dc.miso", serviceCanonicalDNSName("web", "dc1", "miso", &teamA))
	require.Equal(t, "web.service.dc1.miso", serviceCanonicalDNSName("web", "dc1", "miso", structs.DefaultEnterpriseMetaInDefaultPartition()))
	require.Equal(t, "web.service.dc1.miso", serviceCanonicalDNSName("web", "dc1", "miso", nil))
}

// dnsAnswerA sends an A query for question to the agent and gives the
// addresses of the answer.
func dnsAnswerA(t require.TestingT, a *TestAgent, question string) []string {
	m := new(dns.Msg)
	m.SetQuestion(question, dns.TypeA)
	in, _, err := new(dns.Client).Exchange(m, a.DNSAddr())
	require.NoError(t, err)
	addrs := make([]string, 0, len(in.Answer))
	for _, rr := range in.Answer {
		if rec, ok := rr.(*dns.A); ok {
			addrs = append(addrs, rec.A.String())
		}
	}
	return addrs
}

// TestDNS_ServiceLookup_Namespaces resolves the same service name in two
// namespaces with each DNS name form of ADR-0024.
func TestDNS_ServiceLookup_Namespaces(t *testing.T) {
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
	retry.Run(t, func(r *retry.R) {
		_, entry, err := server.FSM().State().SystemMetadataGet(nil, structs.SystemMetadataVirtualIPsEnabled)
		require.NoError(r, err)
		require.NotNil(r, entry)
	})

	ns := structs.NamespaceApplyRequest{Datacenter: "dc1", Op: structs.NamespaceOpUpsert, Namespace: structs.Namespace{Name: "team-a"}}
	var outNS structs.Namespace
	require.NoError(t, a.RPC(context.Background(), "Namespace.Apply", &ns, &outNS))

	teamA := structs.NewEnterpriseMetaInDefaultPartition("team-a")
	regs := []*structs.RegisterRequest{
		{
			Datacenter: "dc1", Node: "node-default", Address: "198.18.0.20",
			Service: &structs.NodeService{Service: "web", Port: 80},
		},
		{
			Datacenter: "dc1", Node: "node-team-a", Address: "198.18.0.10",
			Service: &structs.NodeService{Service: "web", Port: 80, EnterpriseMeta: teamA},
		},
		{
			Datacenter: "dc1", Node: "node-team-a", Address: "198.18.0.10",
			Service: &structs.NodeService{
				Kind: structs.ServiceKindConnectProxy, Service: "web-proxy", Port: 21000,
				Proxy: structs.ConnectProxyConfig{DestinationServiceName: "web"}, EnterpriseMeta: teamA,
			},
		},
	}
	for _, reg := range regs {
		var out struct{}
		require.NoError(t, a.RPC(context.Background(), "Catalog.Register", reg, &out))
	}

	for question, expect := range map[string][]string{
		"web.service.miso.":                            {"198.18.0.20"},
		"web.service.default.ns.miso.":                 {"198.18.0.20"},
		"web.service.team-a.ns.miso.":                  {"198.18.0.10"},
		"web.service.team-a.ns.dc1.dc.miso.":           {"198.18.0.10"},
		"web.service.team-a.ns.default.ap.dc1.dc.miso": {"198.18.0.10"},
		"web.service.team-a.dc1.miso.":                 {"198.18.0.10"},
		"web.connect.team-a.ns.miso.":                  {"198.18.0.10"},
		"web.connect.miso.":                            {},
		"web.service.team-b.ns.miso.":                  {},
		"web.service.team-a.ns.other.ap.miso.":         {},
		"web.service.team_a.ns.miso.":                  {},
		"node-team-a.node.team-a.ns.miso.":             {},
	} {
		t.Run(question, func(t *testing.T) {
			require.ElementsMatch(t, expect, dnsAnswerA(t, a, dns.Fqdn(question)))
		})
	}

	t.Run("virtual", func(t *testing.T) {
		retry.Run(t, func(r *retry.R) {
			require.Len(r, dnsAnswerA(r, a, "web.virtual.team-a.ns.miso."), 1)
		})
		require.Empty(t, dnsAnswerA(t, a, "web.virtual.miso."))
	})
}
