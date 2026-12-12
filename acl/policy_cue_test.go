// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewPolicyFromSource_CUE(t *testing.T) {
	t.Run("rules keep the order of the text", func(t *testing.T) {
		p, err := NewPolicyFromSource(`
			service: {
				zed: policy: "read"
				abc: policy: "write", abc: intentions: "read"
			}
		`, nil, nil)
		require.NoError(t, err)
		require.Equal(t, []*ServiceRule{
			{Name: "zed", Policy: PolicyRead},
			{Name: "abc", Policy: PolicyWrite, Intentions: PolicyRead},
		}, p.Services)
	})

	t.Run("json is cue", func(t *testing.T) {
		p, err := NewPolicyFromSource(`{"key_prefix": {"": {"policy": "list"}}, "operator": "read"}`, nil, nil)
		require.NoError(t, err)
		require.Equal(t, PolicyRead, p.Operator)
		require.Equal(t, []*KeyRule{{Prefix: "", Policy: PolicyList}}, p.KeyPrefixes)
	})

	t.Run("an unknown key is an error", func(t *testing.T) {
		_, err := NewPolicyFromSource(`nodes: foo: policy: "read"`, nil, nil)
		require.ErrorContains(t, err, "Failed to parse ACL rules")
		require.ErrorContains(t, err, "nodes")
	})

	t.Run("an unknown rule field is an error", func(t *testing.T) {
		_, err := NewPolicyFromSource(`node: foo: polcy: "read"`, nil, nil)
		require.ErrorContains(t, err, "polcy")
	})

	t.Run("two values for one rule are a conflict", func(t *testing.T) {
		_, err := NewPolicyFromSource(`
			node: foo: policy: "read"
			node: foo: policy: "write"
		`, nil, nil)
		require.ErrorContains(t, err, "conflicting values")
	})

	t.Run("the same value two times is one rule", func(t *testing.T) {
		p, err := NewPolicyFromSource(`
			node: foo: policy: "read"
			node: foo: policy: "read"
		`, nil, nil)
		require.NoError(t, err)
		require.Len(t, p.Nodes, 1)
	})

	t.Run("hcl is an error", func(t *testing.T) {
		_, err := NewPolicyFromSource(`node "foo" { policy = "read" }`, nil, nil)
		require.ErrorContains(t, err, "Failed to parse ACL rules")
	})

	t.Run("a value that is not concrete is an error", func(t *testing.T) {
		_, err := NewPolicyFromSource(`node: foo: policy: string`, nil, nil)
		require.ErrorContains(t, err, "Failed to parse ACL rules")
	})
}
