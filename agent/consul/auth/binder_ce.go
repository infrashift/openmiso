// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/authmethod"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/template"
)

// bindEnterpriseMeta gives the partition and the namespace of the token of a
// login. The partition is always the partition of the auth method, so an auth
// method cannot give access to another partition (ADR-0025). The first
// namespace rule that matches the identity gives the namespace. Without a
// match, the token is in the namespace of the auth method. Only an auth
// method in the namespace default uses its namespace rules (ADR-0024).
func bindEnterpriseMeta(authMethod *structs.ACLAuthMethod, verifiedIdentity *authmethod.Identity) (acl.EnterpriseMeta, error) {
	methodMeta := acl.NewEnterpriseMetaWithPartition(authMethod.PartitionOrEmpty(), authMethod.NamespaceOrEmpty())
	if !authMethod.InDefaultNamespace() {
		return methodMeta, nil
	}
	for _, rule := range authMethod.NamespaceRules {
		if rule == nil || rule.BindNamespace == "" {
			continue
		}
		if !doesSelectorMatch(rule.Selector, verifiedIdentity.SelectableFields) {
			continue
		}
		ns, err := template.InterpolateHIL(rule.BindNamespace, verifiedIdentity.ProjectedVars, true)
		if err != nil {
			return acl.EnterpriseMeta{}, fmt.Errorf("cannot compute the bind namespace: %w", err)
		}
		ns = acl.NormalizeNamespace(ns)
		if ns != "" {
			if err := acl.ValidateNamespaceName(ns); err != nil {
				return acl.EnterpriseMeta{}, fmt.Errorf("the computed bind namespace is invalid: %w", err)
			}
		}
		return acl.NewEnterpriseMetaWithPartition(authMethod.PartitionOrEmpty(), ns), nil
	}
	return methodMeta, nil
}
