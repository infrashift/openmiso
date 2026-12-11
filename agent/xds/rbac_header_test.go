// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// headerMatcherOf returns the header matcher of the first rule of the
// permission.
func headerMatcherOf(t *testing.T, hdr *structs.IntentionHTTPHeaderPermission) *envoy_route_v3.HeaderMatcher {
	t.Helper()
	perm := convertPermission(&structs.IntentionPermission{
		Action: structs.IntentionActionDeny,
		HTTP:   &structs.IntentionHTTPPermission{Header: []structs.IntentionHTTPHeaderPermission{*hdr}},
	})
	h := perm.GetHeader()
	if h == nil {
		for _, rule := range perm.GetAndRules().GetRules() {
			if rule.GetHeader() != nil {
				h = rule.GetHeader()
				break
			}
		}
	}
	require.NotNil(t, h, "the permission has no header rule")
	return h
}

// TestConvertPermission_HeaderContainsIgnoreCase checks that a header
// permission with Contains or IgnoreCase gives an Envoy string matcher
// (CVE-2024-10006).
func TestConvertPermission_HeaderContainsIgnoreCase(t *testing.T) {
	t.Parallel()

	h := headerMatcherOf(t, &structs.IntentionHTTPHeaderPermission{Name: "x-role", Contains: "admin", IgnoreCase: true})
	require.Equal(t, "x-role", h.Name)
	sm := h.GetStringMatch()
	require.NotNil(t, sm)
	require.True(t, sm.IgnoreCase)
	require.Equal(t, "admin", sm.GetContains())

	h = headerMatcherOf(t, &structs.IntentionHTTPHeaderPermission{Name: "x-role", Exact: "admin", IgnoreCase: true, Invert: true})
	require.True(t, h.InvertMatch)
	require.True(t, h.GetStringMatch().GetIgnoreCase())
	require.Equal(t, "admin", h.GetStringMatch().GetExact())

	// Without Contains and IgnoreCase, the matcher does not change.
	h = headerMatcherOf(t, &structs.IntentionHTTPHeaderPermission{Name: "x-role", Exact: "admin"})
	require.Nil(t, h.GetStringMatch())
	require.Equal(t, "admin", h.GetExactMatch()) //nolint:staticcheck // the old field keeps the golden files the same
}

func TestMakeHeaderStringMatcher(t *testing.T) {
	t.Parallel()

	cases := []struct {
		hdr  structs.IntentionHTTPHeaderPermission
		want *envoy_matcher_v3.StringMatcher
	}{
		{
			hdr:  structs.IntentionHTTPHeaderPermission{Prefix: "a", IgnoreCase: true},
			want: &envoy_matcher_v3.StringMatcher{IgnoreCase: true, MatchPattern: &envoy_matcher_v3.StringMatcher_Prefix{Prefix: "a"}},
		},
		{
			hdr:  structs.IntentionHTTPHeaderPermission{Suffix: "z", IgnoreCase: true},
			want: &envoy_matcher_v3.StringMatcher{IgnoreCase: true, MatchPattern: &envoy_matcher_v3.StringMatcher_Suffix{Suffix: "z"}},
		},
		{
			hdr:  structs.IntentionHTTPHeaderPermission{Contains: "m"},
			want: &envoy_matcher_v3.StringMatcher{MatchPattern: &envoy_matcher_v3.StringMatcher_Contains{Contains: "m"}},
		},
		{hdr: structs.IntentionHTTPHeaderPermission{Present: true, IgnoreCase: true}, want: nil},
	}
	for _, tc := range cases {
		hdr := tc.hdr
		require.Equal(t, tc.want, makeHeaderStringMatcher(&hdr), "header %+v", hdr)
	}
}
