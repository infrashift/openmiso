// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

// TestFillAuthzContext_Namespace checks that each type with a namespace
// puts it in the ACL context. Without it, the ACL check uses the
// namespace of the token (ADR-0024).
func TestFillAuthzContext_Namespace(t *testing.T) {
	t.Parallel()
	team := NewEnterpriseMetaInDefaultPartition("team-a")

	fill := func(f interface{ FillAuthzContext(*acl.AuthorizerContext) }) string {
		var ctx acl.AuthorizerContext
		f.FillAuthzContext(&ctx)
		return ctx.Namespace
	}
	require.Equal(t, "team-a", fill(&DirEntry{EnterpriseMeta: team}))
	require.Equal(t, "team-a", fill(&TxnServiceOp{Service: NodeService{EnterpriseMeta: team}}))
	require.Equal(t, "team-a", fill(&TxnCheckOp{Check: HealthCheck{EnterpriseMeta: team}}))
	require.Equal(t, "team-a", fill(&IntentionMatchEntry{Namespace: "Team-A"}))
	require.Equal(t, "team-b", fill(&IntentionQueryCheck{SourceNS: "team-a", DestinationNS: "team-b"}))
	require.Empty(t, fill(&IntentionMatchEntry{Namespace: "default"}))

	ixn := &Intention{SourceNS: "team-a", DestinationNS: "team-b"}
	var ctx acl.AuthorizerContext
	ixn.FillAuthzContext(&ctx, false)
	require.Equal(t, "team-a", ctx.Namespace)
	ixn.FillAuthzContext(&ctx, true)
	require.Equal(t, "team-b", ctx.Namespace)
}
