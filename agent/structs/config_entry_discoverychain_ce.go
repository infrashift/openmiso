// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

// targetMetaOrParent gives the meta of partition and ns. An empty value
// gives the value of parent, the meta of the config entry. When parent is
// nil too, it gives the default value (ADR-0024, ADR-0025).
func targetMetaOrParent(partition, ns string, parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	if ns == "" && parent != nil {
		ns = parent.NamespaceOrEmpty()
	}
	if partition == "" && parent != nil {
		partition = parent.PartitionOrEmpty()
	}
	entMeta := acl.NewEnterpriseMetaWithPartition(partition, ns)
	return &entMeta
}

// GetEnterpriseMeta gives the partition and the namespace of the
// destination of the route.
func (dest *ServiceRouteDestination) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return targetMetaOrParent(dest.Partition, dest.Namespace, parent)
}

// GetEnterpriseMeta gives the partition and the namespace of the split.
func (split *ServiceSplit) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return targetMetaOrParent(split.Partition, split.Namespace, parent)
}

// GetEnterpriseMeta gives the partition and the namespace of the redirect.
func (redir *ServiceResolverRedirect) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return targetMetaOrParent(redir.Partition, redir.Namespace, parent)
}

// ValidateEnterprise validates the partition, the namespace and the
// sameness group of the redirect.
func (redir *ServiceResolverRedirect) ValidateEnterprise() error {
	if err := validateTargetPartition(redir.Partition); err != nil {
		return err
	}

	if err := validateTargetNamespace(redir.Namespace); err != nil {
		return err
	}

	if redir.SamenessGroup != "" {
		return fmt.Errorf("setting SamenessGroup is not supported yet")
	}

	return nil
}

// GetEnterpriseMeta gives the namespace of the failover, in the partition
// of parent.
func (failover *ServiceResolverFailover) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return targetMetaOrParent("", failover.Namespace, parent)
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

// GetEnterpriseMeta gives the partition and the namespace of the failover
// target.
func (target *ServiceResolverFailoverTarget) GetEnterpriseMeta(parent *acl.EnterpriseMeta) *acl.EnterpriseMeta {
	return targetMetaOrParent(target.Partition, target.Namespace, parent)
}

// ValidateEnterprise validates the partition and the namespace of the
// failover target.
func (redir *ServiceResolverFailoverTarget) ValidateEnterprise() error {
	if err := validateTargetPartition(redir.Partition); err != nil {
		return err
	}
	return validateTargetNamespace(redir.Namespace)
}

// validateTargetPartition gives an error when partition is not empty and not
// a valid partition name. The wildcard is not valid for a target
// (ADR-0025).
func validateTargetPartition(partition string) error {
	normal := acl.NormalizePartition(partition)
	if normal == "" {
		return nil
	}
	return acl.ValidatePartitionName(normal)
}

// validateTargetNamespace gives an error when ns is not empty and not a
// valid namespace name. The wildcard is not valid for a target (ADR-0024).
func validateTargetNamespace(ns string) error {
	if ns == "" {
		return nil
	}
	return acl.ValidateNamespaceName(acl.NamespaceOrDefault(acl.NormalizeNamespace(ns)))
}

// GetEnterpriseMeta gives the partition and the namespace where the server
// compiles the chain (ADR-0024, ADR-0025). An empty value is the value of the
// token, so ResolveTokenAndDefaultMeta must set it.
func (req *DiscoveryChainRequest) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return acl.RequestEnterpriseMeta(req.EvaluateInPartition, req.EvaluateInNamespace)
}

// WithEnterpriseMeta sets the partition and the namespace where the server
// compiles the chain.
func (req *DiscoveryChainRequest) WithEnterpriseMeta(entMeta *acl.EnterpriseMeta) {
	req.EvaluateInNamespace = entMeta.Namespace
	req.EvaluateInPartition = entMeta.Partition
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
