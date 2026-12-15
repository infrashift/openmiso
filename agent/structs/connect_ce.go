// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

// TargetNamespace gives the namespace of the target service (ADR-0024).
func (req *ConnectAuthorizeRequest) TargetNamespace() string {
	return req.NamespaceOrDefault()
}
