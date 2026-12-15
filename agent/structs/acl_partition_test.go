// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
)

// TestACLPolicies_Compile_Partition checks the authorizer cache. Two tokens
// can have the same policies in different partitions. The cache keeps their
// authorizers apart (ADR-0025).
func TestACLPolicies_Compile_Partition(t *testing.T) {
	cache, err := NewACLCaches(&ACLCachesConfig{ParsedPolicies: 4, Authorizers: 4})
	require.NoError(t, err)
	policies := ACLPolicies{&ACLPolicy{ID: "5d5653a1-2c2b-4b36-b083-fc9f1398eb7b", Name: "web", Rules: `service: web: policy: "write"`}}

	inDefault, err := policies.Compile(cache, &acl.Config{})
	require.NoError(t, err)
	inP1, err := policies.Compile(cache, &acl.Config{EnterpriseConfig: acl.EnterpriseConfig{TokenPartition: "p1"}})
	require.NoError(t, err)

	defaultCtx := &acl.AuthorizerContext{}
	p1Ctx := &acl.AuthorizerContext{Partition: "p1"}
	require.Equal(t, acl.Allow, inDefault.ServiceWrite("web", defaultCtx))
	require.Equal(t, acl.Default, inDefault.ServiceWrite("web", p1Ctx))
	require.Equal(t, acl.Allow, inP1.ServiceWrite("web", p1Ctx))
	require.Equal(t, acl.Default, inP1.ServiceWrite("web", defaultCtx), "the cache gives the authorizer of the partition of the token")
}
