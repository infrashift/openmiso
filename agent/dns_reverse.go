// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net"
	"strings"

	"github.com/infrashift/openmiso/lib/assert"
)

const (
	reverseSuffixV4 = ".in-addr.arpa."
	reverseSuffixV6 = ".ip6.arpa."
	// ipv4Labels is the number of labels in a full in-addr.arpa name.
	ipv4Labels = 4
	// ipv6Labels is the number of labels in a full ip6.arpa name. Each label
	// is one hexadecimal digit.
	ipv6Labels = 32
)

// addressFromReverse gives the IP address of a reverse lookup name, for
// example "1.0.0.10.in-addr.arpa." gives "10.0.0.1". The name must be fully
// qualified and in lower case. A name that is not a full in-addr.arpa or
// ip6.arpa name gives "".
func addressFromReverse(name string) string {
	assert.That(strings.HasSuffix(name, "."), "the reverse name must be fully qualified")
	assert.That(name == strings.ToLower(name), "the reverse name must be in lower case")

	var addr string
	switch {
	case strings.HasSuffix(name, reverseSuffixV4):
		addr = ipv4FromLabels(strings.Split(strings.TrimSuffix(name, reverseSuffixV4), "."))
	case strings.HasSuffix(name, reverseSuffixV6):
		addr = ipv6FromLabels(strings.Split(strings.TrimSuffix(name, reverseSuffixV6), "."))
	}
	if addr == "" {
		return ""
	}
	ip := net.ParseIP(addr)
	if ip == nil {
		return ""
	}
	return ip.String()
}

// ipv4FromLabels joins the labels of an in-addr.arpa name in the reverse
// order. A name with the wrong number of labels gives "".
func ipv4FromLabels(labels []string) string {
	assert.That(len(labels) > 0, "strings.Split gives at least one label")
	if len(labels) != ipv4Labels {
		return ""
	}
	parts := make([]string, ipv4Labels)
	for i, l := range labels {
		parts[ipv4Labels-1-i] = l
	}
	addr := strings.Join(parts, ".")
	assert.That(strings.Count(addr, ".") == ipv4Labels-1, "an IPv4 address has a dot between each two labels")
	return addr
}

// ipv6FromLabels joins the digits of an ip6.arpa name in the reverse order,
// with a colon after each group of 4 digits. A name with the wrong number of
// labels, or a label that is not one hexadecimal digit, gives "".
func ipv6FromLabels(labels []string) string {
	if len(labels) != ipv6Labels {
		return ""
	}
	var b strings.Builder
	for i := ipv6Labels - 1; i >= 0; i-- {
		l := labels[i]
		if len(l) != 1 || !strings.ContainsAny(l, "0123456789abcdef") {
			return ""
		}
		b.WriteString(l)
		if i%4 == 0 && i > 0 {
			b.WriteByte(':')
		}
	}
	addr := b.String()
	assert.That(len(addr) == ipv6Labels+ipv6Labels/4-1, "a full IPv6 address has 32 digits and 7 colons")
	assert.That(strings.Count(addr, ":") == ipv6Labels/4-1, "a full IPv6 address has a colon between each two groups")
	return addr
}
