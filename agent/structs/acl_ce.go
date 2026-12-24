// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"

	"github.com/infrashift/openmiso/acl"
)

const (
	// EnterpriseACLPolicyGlobalManagement gives the policy global-management
	// write access in each namespace and each partition (ADR-0024,
	// ADR-0025). The top-level rules apply only in the namespace and the
	// partition of the token. A namespace block has no node rules, because
	// the nodes are not in a namespace. A partition block has them.
	EnterpriseACLPolicyGlobalManagement = `
namespace_prefix: "": {
	policy: "write"
	acl:    "write"
	key_prefix: "": policy: "write"
	service_prefix: "": {
		policy:     "write"
		intentions: "write"
	}
	session_prefix: "": policy: "write"
}
partition_prefix: "": {
	acl:     "write"
	mesh:    "write"
	peering: "write"
	key_prefix: "": policy: "write"
	node_prefix: "": policy: "write"
	service_prefix: "": {
		policy:     "write"
		intentions: "write"
	}
	session_prefix: "": policy: "write"
	namespace_prefix: "": {
		policy: "write"
		acl:    "write"
		key_prefix: "": policy: "write"
		service_prefix: "": {
			policy:     "write"
			intentions: "write"
		}
		session_prefix: "": policy: "write"
	}
}`
	// EnterpriseACLPolicyGlobalReadOnly gives the policy global-read-only
	// read access in each namespace and each partition (ADR-0024,
	// ADR-0025).
	EnterpriseACLPolicyGlobalReadOnly = `
namespace_prefix: "": {
	policy: "read"
	acl:    "read"
	key_prefix: "": policy: "read"
	service_prefix: "": {
		policy:     "read"
		intentions: "read"
	}
	session_prefix: "": policy: "read"
}
partition_prefix: "": {
	acl:     "read"
	mesh:    "read"
	peering: "read"
	key_prefix: "": policy: "read"
	node_prefix: "": policy: "read"
	service_prefix: "": {
		policy:     "read"
		intentions: "read"
	}
	session_prefix: "": policy: "read"
	namespace_prefix: "": {
		policy: "read"
		acl:    "read"
		key_prefix: "": policy: "read"
		service_prefix: "": {
			policy:     "read"
			intentions: "read"
		}
		session_prefix: "": policy: "read"
	}
}`

	// aclPolicyTemplateServiceIdentity is the template used for synthesizing
	// policies for service identities.
	aclPolicyTemplateServiceIdentity = `
service: %[1]q: policy: "write"
service: %[2]q: policy: "write"
service_prefix: "": policy: "read"
node_prefix: "": policy: "read"`

	// A typical Consul node requires two permissions for itself.
	// node:write
	//    - register itself in the catalog
	//    - update its network coordinates
	//    - potentially used to delete services during anti-entropy
	// service:read
	//    - used during anti-entropy to discover all services that
	//      are registered to the node. That way the node can diff
	//      its local state against an accurate depiction of the
	//      remote state.
	aclPolicyTemplateNodeIdentity = `
node: %[1]q: policy: "write"
service_prefix: "": policy: "read"`
)

// ACLAuthMethodEnterpriseFields holds the namespace rules of an auth method
// (ADR-0024).
type ACLAuthMethodEnterpriseFields struct {
	// NamespaceRules select the namespace of a new token. Only an auth method
	// in the namespace default can have them.
	NamespaceRules []*ACLAuthMethodNamespaceRule `json:",omitempty"`
}

// ACLAuthMethodNamespaceRule puts the tokens of an auth method in a
// namespace.
type ACLAuthMethodNamespaceRule struct {
	// Selector is a bexpr expression for the verified identity of the
	// login. An empty selector matches each identity.
	Selector string `json:",omitempty"`
	// BindNamespace is the namespace of the token. It can contain HIL
	// variables of the identity, for example ${serviceaccount.namespace}.
	BindNamespace string `json:",omitempty"`
}

// ACLAuthMethodEnterpriseMeta holds the namespace of the auth method of a
// token. A rule of the auth method can put the token in another namespace
// (ADR-0024).
type ACLAuthMethodEnterpriseMeta struct {
	// AuthMethodNamespace is the namespace of the auth method. It is empty
	// for the namespace default.
	AuthMethodNamespace string `json:",omitempty"`
}

// FillWithEnterpriseMeta sets the namespace of the auth method.
func (m *ACLAuthMethodEnterpriseMeta) FillWithEnterpriseMeta(entMeta *acl.EnterpriseMeta) {
	m.AuthMethodNamespace = entMeta.NamespaceOrEmpty()
}

// ToEnterpriseMeta gives the namespace of the auth method.
func (m *ACLAuthMethodEnterpriseMeta) ToEnterpriseMeta() *acl.EnterpriseMeta {
	entMeta := NewEnterpriseMetaInDefaultPartition(m.AuthMethodNamespace)
	return &entMeta
}

// AuthMethodMeta gives the partition and the namespace of the auth method of
// the token. An auth method makes tokens only in its partition (ADR-0025).
func (t *ACLToken) AuthMethodMeta() *acl.EnterpriseMeta {
	entMeta := acl.NewEnterpriseMetaWithPartition(t.PartitionOrEmpty(), t.AuthMethodNamespace)
	return &entMeta
}

func aclServiceIdentityRules(svc string, _ *acl.EnterpriseMeta) string {
	return fmt.Sprintf(aclPolicyTemplateServiceIdentity, svc, svc+"-sidecar-proxy")
}

func aclNodeIdentityRules(node string, _ *acl.EnterpriseMeta) string {
	return fmt.Sprintf(aclPolicyTemplateNodeIdentity, node)
}

func (p *ACLPolicy) EnterprisePolicyMeta() *acl.EnterprisePolicyMeta {
	return p.ToEnterprisePolicyMeta()
}

func (t *ACLToken) NodeIdentityList() []*ACLNodeIdentity {
	if len(t.NodeIdentities) == 0 {
		return nil
	}

	out := make([]*ACLNodeIdentity, 0, len(t.NodeIdentities))
	for _, n := range t.NodeIdentities {
		out = append(out, n.Clone())
	}
	return out
}

func (r *ACLRole) NodeIdentityList() []*ACLNodeIdentity {
	if len(r.NodeIdentities) == 0 {
		return nil
	}

	out := make([]*ACLNodeIdentity, 0, len(r.NodeIdentities))
	for _, n := range r.NodeIdentities {
		out = append(out, n.Clone())
	}
	return out
}

func IsValidPartitionAndDatacenter(meta acl.EnterpriseMeta, datacenters []string, primaryDatacenter string) bool {
	return true
}
