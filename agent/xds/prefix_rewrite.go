// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"regexp"
	"strings"

	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"

	"github.com/infrashift/openmiso/lib/assert"
)

// applyPrefixRewrite sets the path rewrite of a route action.
//
// Envoy prefix_rewrite replaces the matched prefix as it is. A route for the
// prefix "/v1" with the rewrite "/" then sends "/v1/a" as "//a". When the
// route matches a prefix and the rewrite ends with "/", a regex rewrite
// replaces the prefix and each "/" after it. "/v1/a" then becomes "/a", and
// "/v1" becomes "/".
func applyPrefixRewrite(action *envoy_route_v3.RouteAction, match *envoy_route_v3.RouteMatch, rewrite string) {
	assert.That(action != nil, "the route action must not be nil")
	assert.That(rewrite != "", "the rewrite must not be empty")

	prefix := match.GetPrefix()
	// The regex engine reads a "\\" in the rewrite as a special character.
	if prefix == "" || !strings.HasSuffix(rewrite, "/") || strings.Contains(rewrite, `\`) {
		action.PrefixRewrite = rewrite
		return
	}
	action.RegexRewrite = &envoy_matcher_v3.RegexMatchAndSubstitute{
		Pattern:      makeEnvoyRegexMatch("^" + regexp.QuoteMeta(strings.TrimSuffix(prefix, "/")) + "/*"),
		Substitution: rewrite,
	}
	assert.That(action.PrefixRewrite == "", "the action has only one rewrite")
}
