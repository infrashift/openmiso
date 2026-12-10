// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// headerIntention returns a service-intentions entry with one header
// permission.
func headerIntention(hdr *IntentionHTTPHeaderPermission) *ServiceIntentionsConfigEntry {
	return &ServiceIntentionsConfigEntry{
		Kind: ServiceIntentions,
		Name: "test",
		Sources: []*SourceIntention{{
			Name: "foo",
			Permissions: []*IntentionPermission{{
				Action: IntentionActionDeny,
				HTTP:   &IntentionHTTPPermission{Header: []IntentionHTTPHeaderPermission{*hdr}},
			}},
		}},
	}
}

// TestServiceIntentions_HeaderContainsIgnoreCase checks the config entry
// rules for the header fields of CVE-2024-10006.
func TestServiceIntentions_HeaderContainsIgnoreCase(t *testing.T) {
	t.Parallel()

	valid := []IntentionHTTPHeaderPermission{
		{Name: "x-role", Contains: "admin"},
		{Name: "x-role", Contains: "admin", IgnoreCase: true},
		{Name: "x-role", Exact: "admin", IgnoreCase: true},
		{Name: "x-role", Prefix: "adm", IgnoreCase: true},
		{Name: "x-role", Suffix: "min", IgnoreCase: true},
	}
	for i := range valid {
		hdr := valid[i]
		entry := headerIntention(&hdr)
		require.NoError(t, entry.Normalize())
		require.NoError(t, entry.Validate(), "header %+v", hdr)
	}

	invalid := map[string]IntentionHTTPHeaderPermission{
		"should only contain one of": {Name: "x-role", Contains: "admin", Exact: "admin"},
		"can use IgnoreCase only":    {Name: "x-role", Regex: "admin", IgnoreCase: true},
	}
	for want := range invalid {
		hdr := invalid[want]
		entry := headerIntention(&hdr)
		require.NoError(t, entry.Normalize())
		require.ErrorContains(t, entry.Validate(), want, "header %+v", hdr)
	}
	entry := headerIntention(&IntentionHTTPHeaderPermission{Name: "x-role", Present: true, IgnoreCase: true})
	require.NoError(t, entry.Normalize())
	require.ErrorContains(t, entry.Validate(), "can use IgnoreCase only")
}

func TestDecodeConfigEntry_HeaderContainsIgnoreCase(t *testing.T) {
	t.Parallel()

	raw := map[string]interface{}{
		"kind": ServiceIntentions,
		"name": "test",
		"sources": []interface{}{map[string]interface{}{
			"name": "foo",
			"permissions": []interface{}{map[string]interface{}{
				"action": "deny",
				"http": map[string]interface{}{
					"header": []interface{}{map[string]interface{}{
						"name":        "x-role",
						"contains":    "admin",
						"ignore_case": true,
					}},
				},
			}},
		}},
	}
	entry, err := DecodeConfigEntry(raw)
	require.NoError(t, err)
	ixn, ok := entry.(*ServiceIntentionsConfigEntry)
	require.True(t, ok)
	hdr := ixn.Sources[0].Permissions[0].HTTP.Header[0]
	require.Equal(t, IntentionHTTPHeaderPermission{Name: "x-role", Contains: "admin", IgnoreCase: true}, hdr)
}
