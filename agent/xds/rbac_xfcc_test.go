// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestXFCCPrincipal_FieldsAfterURI checks that the peered XFCC principal
// matches a component with fields after the URI field, such as DNS.
func TestXFCCPrincipal_FieldsAfterURI(t *testing.T) {
	t.Parallel()

	src := rbacService{
		ServiceName:       structs.NewServiceName("web", nil),
		Peer:              "peer-a",
		TrustDomain:       "peer.consul",
		ExportedPartition: "default",
	}
	principal := xfccPrincipal(src)
	pattern := principal.GetHeader().GetStringMatch().GetSafeRegex().GetRegex()
	require.NotEmpty(t, pattern)
	re := regexp.MustCompile(pattern)

	const gw = `By=spiffe://local.consul/gateway/mesh/dc/dc1;Hash=abc;Subject="";`
	const web = `URI=spiffe://peer.consul/ns/default/dc/dc2/svc/web`
	cases := map[string]bool{
		gw + web:                             true,
		gw + web + `;DNS=web.example`:        true,
		gw + web + `;DNS=a;DNS=b,By=x;URI=y`: true,
		gw + web + `,By=x;URI=y`:             true,
		gw + web + `x;DNS=web.example`:       false,
		gw + `URI=spiffe://peer.consul/ns/default/dc/dc2/svc/api,By=x;` + web: false,
	}
	for header, want := range cases {
		require.Equal(t, want, re.MatchString(header), header)
	}
}
