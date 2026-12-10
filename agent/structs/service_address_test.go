// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNodeService_Validate_Addresses(t *testing.T) {
	t.Parallel()

	for addr, valid := range map[string]bool{
		"":                 true,
		"10.0.0.1":         true,
		"2001:db8::1":      true,
		"fe80::1%eth0":     true,
		"web.example.com":  true,
		"localhost":        true,
		"unix:///tmp/sock": true,
		"10.0.0.256":       false,
		"1.2.3":            false,
		"10.0.0.1.":        false,
		"2001:db8::g1":     true, // a ":" with a non-hex letter is not IP-like
		"2001:db8:::1":     false,
		"[::1]":            true, // brackets are not IP-like
	} {
		svc := &NodeService{Service: "web", Address: addr}
		err := svc.Validate()
		require.Equal(t, valid, err == nil, "address %q: %v", addr, err)

		tagged := &NodeService{Service: "web", TaggedAddresses: map[string]ServiceAddress{"lan": {Address: addr}}}
		err = tagged.Validate()
		require.Equal(t, valid, err == nil, "tagged address %q: %v", addr, err)
	}
}
