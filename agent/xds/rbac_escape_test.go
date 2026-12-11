// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestMakeSpiffePattern_EscapesNames checks that a regular expression
// character in a name matches only itself (CVE-2026-88021).
func TestMakeSpiffePattern_EscapesNames(t *testing.T) {
	t.Parallel()

	src := rbacService{
		ServiceName: structs.NewServiceName("web.api", nil),
		TrustDomain: "test.consul",
	}
	re := regexp.MustCompile(makeSpiffePattern(src))

	cases := []struct {
		id    string
		match bool
	}{
		{id: "spiffe://test.consul/ns/default/dc/dc1/svc/web.api", match: true},
		{id: "spiffe://test.consul/ns/default/dc/dc1/svc/webXapi", match: false},
		{id: "spiffe://testXconsul/ns/default/dc/dc1/svc/web.api", match: false},
	}
	for _, tc := range cases {
		require.Equal(t, tc.match, re.MatchString(tc.id), "ID %s", tc.id)
	}
}

func TestMakeSpiffePattern_Wildcard(t *testing.T) {
	t.Parallel()

	src := rbacService{
		ServiceName: structs.NewServiceName(structs.WildcardSpecifier, nil),
		TrustDomain: "test.consul",
	}
	re := regexp.MustCompile(makeSpiffePattern(src))
	require.True(t, re.MatchString("spiffe://test.consul/ns/default/dc/dc1/svc/any-name"))
	require.False(t, re.MatchString("spiffe://test.consul/ns/default/dc/dc1/svc/a/b"))
}

func TestMakeSpiffeMeshGatewayPattern_EscapesNames(t *testing.T) {
	t.Parallel()

	re := regexp.MustCompile(makeSpiffeMeshGatewayPattern("test.consul", "default"))
	require.True(t, re.MatchString("spiffe://test.consul/gateway/mesh/dc/dc1"))
	require.False(t, re.MatchString("spiffe://testXconsul/gateway/mesh/dc/dc1"))
}
