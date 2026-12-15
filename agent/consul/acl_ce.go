// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"log/slog"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// EnterpriseACLResolverDelegate gives the resolver the namespaces
// (ADR-0024).
type EnterpriseACLResolverDelegate interface {
	// ResolveNamespace gives the namespace with the name, or nil when it
	// does not exist. A client reads it with the token.
	ResolveNamespace(partition, name, token string) (*structs.Namespace, error)
}

func (s *Server) replicationEnterpriseMeta() *acl.EnterpriseMeta {
	return structs.ReplicationEnterpriseMeta()
}

func serverPartitionInfo(s *Server) acl.ExportFetcher {
	return &partitionInfoNoop{}
}

func newACLConfig(_ acl.ExportFetcher, _ *slog.Logger) *acl.Config {
	return &acl.Config{
		WildcardName: structs.WildcardSpecifier,
	}
}

// requirePartition gives the partition of entMeta its normal form. Then it
// gives ErrPartitionNotFound when the partition is not default and not the
// wildcard. TODO(ADR-0025): step 4 accepts each partition that exists.
func requirePartition(entMeta *acl.EnterpriseMeta) error {
	entMeta.NormalizePartition()
	if p := entMeta.PartitionOrEmpty(); p != "" && p != acl.WildcardPartitionName {
		return fmt.Errorf("%w: %q", acl.ErrPartitionNotFound, p)
	}
	return nil
}

// requireNamespace gives the namespace of entMeta its normal form. Then it
// gives ErrNamespaceNotFound when the namespace is not default, not the
// wildcard and does not exist (ADR-0024). A namespace with a delete request
// still exists: a read can use it, and the state store refuses a write.
func (r *ACLResolver) requireNamespace(entMeta *acl.EnterpriseMeta, identity structs.ACLIdentity) error {
	entMeta.NormalizeNamespace()
	name := entMeta.NamespaceOrEmpty()
	if name == "" || name == acl.WildcardName {
		return nil
	}
	if err := acl.ValidateNamespaceName(name); err != nil {
		return err
	}
	var ns *structs.Namespace
	var err error
	if identity != nil {
		ns, err = r.backend.ResolveNamespace(entMeta.PartitionOrEmpty(), name, identity.SecretToken())
	} else {
		ns, err = r.backend.ResolveNamespace(entMeta.PartitionOrEmpty(), name, "")
	}
	if err != nil {
		return err
	}
	if ns == nil {
		return fmt.Errorf("%w: %q", acl.ErrNamespaceNotFound, name)
	}
	return nil
}

// resolveEnterpriseDefaultsForIdentity gives the authorizer of the policy
// defaults and the role defaults of the namespace of the identity. It reads
// the namespace each time, so a change of the defaults applies to each
// token at once (ADR-0024). It gives nil when the namespace has no defaults.
func (r *ACLResolver) resolveEnterpriseDefaultsForIdentity(identity structs.ACLIdentity) (acl.Authorizer, error) {
	entMeta := identity.EnterpriseMetadata()
	if entMeta == nil {
		entMeta = structs.DefaultEnterpriseMetaInDefaultPartition()
	}
	ns, err := r.backend.ResolveNamespace(entMeta.PartitionOrEmpty(), entMeta.NamespaceOrDefault(), identity.SecretToken())
	if err != nil || ns == nil || ns.ACLs == nil {
		return nil, err
	}
	defaults := &namespaceDefaultsIdentity{
		ACLIdentity: identity,
		policyIDs:   aclLinkIDs(ns.ACLs.PolicyDefaults),
		roleIDs:     aclLinkIDs(ns.ACLs.RoleDefaults),
	}
	if len(defaults.policyIDs) == 0 && len(defaults.roleIDs) == 0 {
		return nil, nil
	}
	policies, err := r.resolvePoliciesForIdentity(defaults)
	if err != nil || len(policies) == 0 {
		return nil, err
	}
	var conf acl.Config
	if r.aclConf != nil {
		conf = *r.aclConf
	}
	setEnterpriseConf(entMeta, &conf)
	return policies.Compile(r.cache, &conf)
}

// namespaceDefaultsIdentity is an identity with the policy defaults and the
// role defaults of a namespace. It has the ID, the secret and the namespace
// of the token, and no service or node identities.
type namespaceDefaultsIdentity struct {
	structs.ACLIdentity
	policyIDs []string
	roleIDs   []string
}

// PolicyIDs gives the IDs of the policy defaults.
func (d *namespaceDefaultsIdentity) PolicyIDs() []string { return d.policyIDs }

// RoleIDs gives the IDs of the role defaults.
func (d *namespaceDefaultsIdentity) RoleIDs() []string { return d.roleIDs }

// ServiceIdentityList gives no service identities.
func (d *namespaceDefaultsIdentity) ServiceIdentityList() []*structs.ACLServiceIdentity {
	return nil
}

// NodeIdentityList gives no node identities.
func (d *namespaceDefaultsIdentity) NodeIdentityList() []*structs.ACLNodeIdentity {
	return nil
}

// aclLinkIDs gives the IDs of the links that have an ID.
func aclLinkIDs(links []structs.ACLLink) []string {
	ids := make([]string, 0, len(links))
	for _, l := range links {
		if l.ID != "" {
			ids = append(ids, l.ID)
		}
	}
	return ids
}

// resolveEnterpriseIdentityAndRoles will resolve an enterprise identity to an additional set of roles
func (_ *ACLResolver) resolveEnterpriseIdentityAndRoles(_ structs.ACLIdentity) (structs.ACLIdentity, structs.ACLRoles, error) {
	// this function does nothing in CE
	return nil, nil, nil
}

// resolveEnterpriseIdentityAndPolicies will resolve an enterprise identity to an additional set of policies
func (_ *ACLResolver) resolveEnterpriseIdentityAndPolicies(_ structs.ACLIdentity) (structs.ACLIdentity, structs.ACLPolicies, error) {
	// this function does nothing in CE
	return nil, nil, nil
}

// resolveLocallyManagedEnterpriseToken will resolve a managed service provider token to an identity and authorizer
func (_ *ACLResolver) resolveLocallyManagedEnterpriseToken(_ string) (structs.ACLIdentity, acl.Authorizer, bool) {
	return nil, nil, false
}

// setEnterpriseConf sets the partition and the namespace of the token in
// conf. A nil entMeta is the namespace default of the default partition
// (ADR-0024, ADR-0025).
func setEnterpriseConf(entMeta *acl.EnterpriseMeta, conf *acl.Config) {
	var partition, ns string
	if entMeta != nil {
		partition, ns = entMeta.PartitionOrEmpty(), entMeta.NamespaceOrEmpty()
	}
	conf.TokenNamespace = ns
	conf.TokenPartition = partition
}
