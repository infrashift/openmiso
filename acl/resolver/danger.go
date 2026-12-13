// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package resolver holds the result of an ACL token resolve.
package resolver

import "github.com/infrashift/openmiso/acl"

// DangerNoAuth is an ACL resolver that allows all operations. Use it only
// where a different part of the program does the authorization, or where
// no authorization is necessary.
type DangerNoAuth struct{}

// ResolveTokenAndDefaultMeta returns an authorizer that allows all
// operations, also the management operations.
func (DangerNoAuth) ResolveTokenAndDefaultMeta(string, *acl.EnterpriseMeta, *acl.AuthorizerContext) (Result, error) {
	return Result{Authorizer: acl.ManageAll()}, nil
}
