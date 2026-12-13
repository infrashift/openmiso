// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	envoy_matcher_v3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// makeHeaderStringMatcher returns the string matcher of a header permission
// that uses Contains or IgnoreCase (CVE-2024-10006). It returns nil when the
// permission has no Exact, Prefix, Suffix or Contains value. The config entry
// check does not let this occur.
func makeHeaderStringMatcher(hdr *structs.IntentionHTTPHeaderPermission) *envoy_matcher_v3.StringMatcher {
	assert.That(hdr != nil, "the header permission must not be nil")
	sm := &envoy_matcher_v3.StringMatcher{IgnoreCase: hdr.IgnoreCase}
	switch {
	case hdr.Exact != "":
		sm.MatchPattern = &envoy_matcher_v3.StringMatcher_Exact{Exact: hdr.Exact}
	case hdr.Prefix != "":
		sm.MatchPattern = &envoy_matcher_v3.StringMatcher_Prefix{Prefix: hdr.Prefix}
	case hdr.Suffix != "":
		sm.MatchPattern = &envoy_matcher_v3.StringMatcher_Suffix{Suffix: hdr.Suffix}
	case hdr.Contains != "":
		sm.MatchPattern = &envoy_matcher_v3.StringMatcher_Contains{Contains: hdr.Contains}
	default:
		return nil
	}
	assert.That(sm.MatchPattern != nil, "a string matcher has a match pattern")
	return sm
}
