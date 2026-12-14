// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

func TestAddressFromReverse(t *testing.T) {
	cases := map[string]string{
		"1.0.0.10.in-addr.arpa.":      "10.0.0.1",
		"255.2.168.192.in-addr.arpa.": "192.168.2.255",
		"0.0.10.in-addr.arpa.":        "",
		"1.1.0.0.10.in-addr.arpa.":    "",
		"x.0.0.10.in-addr.arpa.":      "",
		"300.0.0.10.in-addr.arpa.":    "",
		"in-addr.arpa.":               "",
		"1.0.0.10.example.":           "",
		".":                           "",
		"1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa.":  "2001:db8::1",
		"1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.ip6.arpa.":    "",
		"g.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa.":  "",
		"10.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa.": "",
	}
	for name, want := range cases {
		require.Equal(t, want, addressFromReverse(name), name)
	}
}

// TestAddressFromReverse_RoundTrip checks that the parser reads each name
// that dns.ReverseAddr makes.
func TestAddressFromReverse_RoundTrip(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.20.30.40", "::1", "2001:db8:0:1::42", "fe80::1:2:3:4"} {
		name, err := dns.ReverseAddr(addr)
		require.NoError(t, err)
		require.Equal(t, addr, addressFromReverse(name), name)
	}
}
