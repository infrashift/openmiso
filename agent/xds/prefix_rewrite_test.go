// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"regexp"
	"strings"
	"testing"

	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"github.com/stretchr/testify/require"
)

// rewritePath applies a route action rewrite to a path, as Envoy does.
func rewritePath(t *testing.T, action *envoy_route_v3.RouteAction, prefix, path string) string {
	t.Helper()
	if rr := action.GetRegexRewrite(); rr != nil {
		re := regexp.MustCompile(rr.GetPattern().GetRegex())
		return re.ReplaceAllLiteralString(path, rr.GetSubstitution())
	}
	require.True(t, strings.HasPrefix(path, prefix))
	return action.GetPrefixRewrite() + strings.TrimPrefix(path, prefix)
}

func TestApplyPrefixRewrite(t *testing.T) {
	t.Parallel()

	cases := []struct {
		prefix, rewrite, path, want string
	}{
		{"/v1", "/", "/v1/dashboard", "/dashboard"},
		{"/v1", "/", "/v1", "/"},
		{"/v1/", "/", "/v1/dashboard", "/dashboard"},
		{"/v1", "/api/", "/v1/dashboard", "/api/dashboard"},
		{"/v1", "/api", "/v1/dashboard", "/api/dashboard"},
		{"/", "/x/", "/dashboard", "/x/dashboard"},
		{"/a.b", "/", "/a.b/c", "/c"},
		{"/a.b", "/", "/aXb/c", "/aXb/c"},
	}
	for _, tc := range cases {
		action := &envoy_route_v3.RouteAction{}
		match := &envoy_route_v3.RouteMatch{PathSpecifier: &envoy_route_v3.RouteMatch_Prefix{Prefix: tc.prefix}}
		applyPrefixRewrite(action, match, tc.rewrite)
		got := tc.path
		if strings.HasPrefix(tc.path, tc.prefix) {
			got = rewritePath(t, action, tc.prefix, tc.path)
		}
		require.Equal(t, tc.want, got, "prefix %q rewrite %q path %q", tc.prefix, tc.rewrite, tc.path)
	}

	// A route without a prefix match keeps prefix_rewrite.
	action := &envoy_route_v3.RouteAction{}
	exact := &envoy_route_v3.RouteMatch{PathSpecifier: &envoy_route_v3.RouteMatch_Path{Path: "/v1"}}
	applyPrefixRewrite(action, exact, "/")
	require.Equal(t, "/", action.PrefixRewrite)
	require.Nil(t, action.RegexRewrite)
}
