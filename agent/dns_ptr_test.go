// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/testrpc"
)

// TestDNS_ReverseLookup_NotFound checks that a PTR query with no record gets
// NXDOMAIN, and not SERVFAIL, from an agent without recursors.
func TestDNS_ReverseLookup_NotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()

	a := NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })
	testrpc.WaitForLeader(t, a.RPC, "dc1")

	m := new(dns.Msg)
	m.SetQuestion("4.3.2.1.in-addr.arpa.", dns.TypePTR)
	in, _, err := new(dns.Client).Exchange(m, a.DNSAddr())
	require.NoError(t, err)
	require.Equal(t, dns.RcodeNameError, in.Rcode, dns.RcodeToString[in.Rcode])
	require.Empty(t, in.Answer)
}
