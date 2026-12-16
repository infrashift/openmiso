// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"fmt"
	"log/slog"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// EnterpriseACLResolverDelegate gives the resolver the namespaces and the
// partitions (ADR-0024, ADR-0025).
type EnterpriseACLResolverDelegate interface {
	// ResolveNamespace gives the namespace with the name, or nil when it
	// does not exist. A client reads it with the token.
	ResolveNamespace(partition, name, token string) (*structs.Namespace, error)
	// ResolvePartition gives the partition with the name, or nil when it
	// does not exist. A client reads it with the token.
	ResolvePartition(name, token string) (*structs.Partition, error)
}

func (s *Server) replicationEnterpriseMeta() *acl.EnterpriseMeta {
	return structs.ReplicationEnterpriseMeta()
}

// serverPartitionInfo gives the exports from the state store of the server.
func serverPartitionInfo(s *Server) acl.ExportFetcher {
	return &serverExports{srv: s}
}

// newACLConfig gives the ACL configuration of the resolver. A nil exports
// means that an export gives no access.
func newACLConfig(exports acl.ExportFetcher, _ *slog.Logger) *acl.Config {
	return &acl.Config{
		WildcardName:     structs.WildcardSpecifier,
		EnterpriseConfig: acl.EnterpriseConfig{Exports: exports},
	}
}

// serverExports reads the exported services from the state store of a
// server (ADR-0025). After an error it gives false, so an error gives no
// access.
type serverExports struct {
	srv *Server
}

// ServiceExported implements acl.ExportFetcher.
func (e *serverExports) ServiceExported(partition, ns, service, consumer string) bool {
	ok, err := e.srv.fsm.State().ServiceExportedToPartition(partition, ns, service, consumer)
	if err != nil {
		e.srv.logger.Error("failed to read the exported services", "partition", acl.PartitionOrDefault(partition), "error", err)
		return false
	}
	return ok
}

// NodeExported implements acl.ExportFetcher.
func (e *serverExports) NodeExported(partition, node, consumer string) bool {
	ok, err := e.srv.fsm.State().NodeExportedToPartition(partition, node, consumer)
	if err != nil {
		e.srv.logger.Error("failed to read the exported services of a node", "partition", acl.PartitionOrDefault(partition), "node", node, "error", err)
		return false
	}
	return ok
}

// identitySecret gives the secret of the identity, or "" for no identity.
func identitySecret(identity structs.ACLIdentity) string {
	if identity == nil {
		return ""
	}
	return identity.SecretToken()
}

// requireTenancy checks that the partition and the namespace of entMeta exist.
// The namespace of an object of a peer is a name of the peer, so the function
// checks only that the name is valid (ADR-0025).
func (r *ACLResolver) requireTenancy(entMeta *acl.EnterpriseMeta, identity structs.ACLIdentity, peer string) error {
	if err := r.requirePartition(entMeta, identity); err != nil {
		return err
	}
	if peer != "" {
		return acl.CheckPeerNamespace(entMeta)
	}
	return r.requireNamespace(entMeta, identity)
}

// requirePartition gives the partition of entMeta its normal form. Then it
// gives ErrPartitionNotFound when the partition is not default, not the
// wildcard and does not exist (ADR-0025). A partition with a delete request
// still exists: a read can use it, and the state store refuses a write.
// Only the primary datacenter has partitions, so a secondary datacenter
// refuses each partition other than default.
func (r *ACLResolver) requirePartition(entMeta *acl.EnterpriseMeta, identity structs.ACLIdentity) error {
	entMeta.NormalizePartition()
	name := entMeta.PartitionOrEmpty()
	if name == "" || name == acl.WildcardPartitionName {
		return nil
	}
	if err := acl.ValidatePartitionName(name); err != nil {
		return err
	}
	p, err := r.backend.ResolvePartition(name, identitySecret(identity))
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("%w: %q", acl.ErrPartitionNotFound, name)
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

// TemplatedPolicyList gives no templated policies.
func (d *namespaceDefaultsIdentity) TemplatedPolicyList() []*structs.ACLTemplatedPolicy {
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
