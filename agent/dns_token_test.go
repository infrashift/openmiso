// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	agenttoken "github.com/infrashift/openmiso/agent/token"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/testrpc"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

// TestDNS_DNSToken checks the DNS token (ADR-0034). With default deny and no
// DNS token, DNS uses the anonymous token and gives no answer. With a DNS
// token that has the builtin/dns template, DNS gives the answer. An HTTP
// request without a token stays at the anonymous token.
func TestDNS_DNSToken(t *testing.T) {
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
	_, err := client.Catalog().Register(&api.CatalogRegistration{
		Node: "node-bao", Address: "198.18.0.40",
		Service: &api.AgentService{Service: "bao", Port: 8200},
	}, nil)
	require.NoError(t, err)

	lookup := func() int {
		m := new(dns.Msg)
		m.SetQuestion("bao.service.miso.", dns.TypeA)
		in, _, lookupErr := new(dns.Client).Exchange(m, a.DNSAddr())
		require.NoError(t, lookupErr)
		return len(in.Answer)
	}
	require.Equal(t, 0, lookup())

	token, _, err := client.ACL().TokenCreate(&api.ACLToken{
		TemplatedPolicies: []*api.ACLTemplatedPolicy{{TemplateName: "builtin/dns"}},
	}, nil)
	require.NoError(t, err)
	_, err = client.Agent().UpdateDNSToken(token.SecretID, nil)
	require.NoError(t, err)
	require.Equal(t, token.SecretID, a.tokens.DNSToken())
	require.Empty(t, a.tokens.UserToken())
	require.Equal(t, 1, lookup())

	anonConf := api.DefaultConfig()
	anonConf.Address = a.HTTPAddr()
	anon, err := api.NewClient(anonConf)
	require.NoError(t, err)
	services, _, err := anon.Catalog().Services(nil)
	require.NoError(t, err)
	require.NotContains(t, services, "bao")

	a.tokens.UpdateDNSToken("", agenttoken.TokenSourceAPI)
	require.Equal(t, 0, lookup())
}
