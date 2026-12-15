// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// namespaceOrParent gives the meta of ns. When ns is empty, it gives the
// namespace of parent, the meta of the config entry. When parent is nil
// too, it gives the default namespace (ADR-0024).
func namespaceOrParent(ns string, parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	if ns == "" && parent != nil {
		ns = parent.NamespaceOrEmpty()
	}
	entMeta := NewEnterpriseMetaInDefaultPartition(ns)
	return &entMeta
}

// GetEnterpriseMeta gives the namespace of the destination of the route.
func (dest *ServiceRouteDestination) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return namespaceOrParent(dest.Namespace, parent)
}

// GetEnterpriseMeta gives the namespace of the split.
func (split *ServiceSplit) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return namespaceOrParent(split.Namespace, parent)
}

// GetEnterpriseMeta gives the namespace of the redirect.
func (redir *ServiceResolverRedirect) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return namespaceOrParent(redir.Namespace, parent)
}

// ValidateEnterprise validates that enterprise fields are only set
// with enterprise binaries.
func (redir *ServiceResolverRedirect) ValidateEnterprise() error {
	if redir.Partition != "" {
		return fmt.Errorf("setting Partition is not supported yet")
	}

	if err := validateTargetNamespace(redir.Namespace); err != nil {
		return err
	}

	if redir.SamenessGroup != "" {
		return fmt.Errorf("setting SamenessGroup is not supported yet")
	}

	return nil
}

// GetEnterpriseMeta gives the namespace of the failover.
func (failover *ServiceResolverFailover) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return namespaceOrParent(failover.Namespace, parent)
}

// ValidateEnterprise validates that enterprise fields are only set
// with enterprise binaries.
func (failover *ServiceResolverFailover) ValidateEnterprise() error {
	if err := validateTargetNamespace(failover.Namespace); err != nil {
		return err
	}

	if failover.SamenessGroup != "" {
		return fmt.Errorf("setting SamenessGroup is not supported yet")
	}

	return nil
}

// GetEnterpriseMeta gives the namespace of the failover target.
func (target *ServiceResolverFailoverTarget) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return namespaceOrParent(target.Namespace, parent)
}

// ValidateEnterprise validates that enterprise fields are only set
// with enterprise binaries.
func (redir *ServiceResolverFailoverTarget) ValidateEnterprise() error {
	if redir.Partition != "" {
		return fmt.Errorf("setting Partition is not supported yet")
	}

	return validateTargetNamespace(redir.Namespace)
}

// validateTargetNamespace gives an error when ns is not empty and not a
// valid namespace name. The wildcard is not valid for a target (ADR-0024).
func validateTargetNamespace(ns string) error {
	if ns == "" {
		return nil
	}
	return acl.ValidateNamespaceName(acl.NamespaceOrDefault(acl.NormalizeNamespace(ns)))
}

// GetEnterpriseMeta gives the namespace where the server compiles the
// chain (ADR-0024).
func (req *DiscoveryChainRequest) GetEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := NewEnterpriseMetaInDefaultPartition(req.EvaluateInNamespace)
	return &entMeta
}

// WithEnterpriseMeta sets the namespace where the server compiles the
// chain.
func (req *DiscoveryChainRequest) WithEnterpriseMeta(entMeta *acl.EnterpriseMeta) {
	req.EvaluateInNamespace = entMeta.NamespaceOrEmpty()
}

// ValidateEnterprise validates that enterprise fields are only set
// with enterprise binaries.
func (f *ServiceResolverFailoverPolicy) ValidateEnterprise() error {
	if f == nil {
		return nil
	}

	if f.Mode != "" {
		return fmt.Errorf("setting failover policies is not supported yet")
	}

	return nil
}

// RelatedSamenessGroups doesn't return anything in community edition.
func (e *ServiceResolverConfigEntry) RelatedSamenessGroups() []string {
	return nil
}

func (pbl *ServiceResolverPrioritizeByLocality) validate() error {
	var zero ServiceResolverPrioritizeByLocality
	if pbl == nil || *pbl == zero {
		return nil
	}
	return fmt.Errorf("prioritize-by-locality is not supported yet ")
}
