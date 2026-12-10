// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"net/netip"
	"strings"
)

// looksLikeIP tells if a service address can only be an IP address. An IPv4
// form has only digits and dots. An IPv6 form has a ":" and only hex digits,
// dots, ":" and an optional zone after "%". A host name has none of these
// forms.
func looksLikeIP(addr string) bool {
	host := addr
	if zone := strings.IndexByte(addr, '%'); zone >= 0 {
		host = addr[:zone]
	}
	hasColon := strings.Contains(host, ":")
	hasDot := strings.Contains(host, ".")
	for _, r := range host {
		switch {
		case r >= '0' && r <= '9', r == '.':
		case r == ':':
		case hasColon && (r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'):
		default:
			return false
		}
	}
	return hasColon || hasDot
}

// validateServiceAddress returns an error for an address that looks like an
// IP address but is not a valid one, such as "10.0.0.256" or "1.2.3".
func validateServiceAddress(field, addr string) error {
	if addr == "" || !looksLikeIP(addr) {
		return nil
	}
	if _, err := netip.ParseAddr(addr); err != nil {
		return fmt.Errorf("%s %q is not a valid IP address", field, addr)
	}
	return nil
}

// validateAddresses checks the address and the tagged addresses of the
// service.
func (s *NodeService) validateAddresses() error {
	if err := validateServiceAddress("Address", s.Address); err != nil {
		return err
	}
	for tag, addr := range s.TaggedAddresses {
		if err := validateServiceAddress(fmt.Sprintf("TaggedAddresses[%s].Address", tag), addr.Address); err != nil {
			return err
		}
	}
	return nil
}
