// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/infrashift/openmiso/acl"
)

// DefaultNamespaceDescription is the description of the default namespace.
const DefaultNamespaceDescription = "Builtin Default Namespace"

// ACLLink is a link to an ACL policy or an ACL role, by ID or by name.
type ACLLink struct {
	ID   string
	Name string
}

// NamespaceACLConfig holds the ACL defaults of a namespace. The resolver uses
// the rules of these policies and roles only when no rule of the token
// applies (ADR-0024).
type NamespaceACLConfig struct {
	PolicyDefaults []ACLLink `json:",omitempty"`
	RoleDefaults   []ACLLink `json:",omitempty"`
}

// Namespace is the definition of a namespace (ADR-0024).
type Namespace struct {
	// Name is the name of the namespace. It is a DNS label in lowercase.
	Name string
	// Partition is the partition of the namespace. An empty value is the
	// default partition. Each partition has its own namespaces (ADR-0025).
	Partition string `json:",omitempty"`
	// Description is free text. OpenMiso does not use it.
	Description string `json:",omitempty"`
	// ACLs holds the policy defaults and the role defaults.
	ACLs *NamespaceACLConfig `json:",omitempty"`
	// Meta is the metadata of the namespace.
	Meta map[string]string `json:",omitempty"`
	// DeletedAt is the time of the delete request. The server deletes the
	// data of the namespace, and then the namespace.
	DeletedAt *time.Time `json:",omitempty" bexpr:"-"`

	RaftIndex `bexpr:"-"`
}

// DefaultNamespace gives the definition of the default namespace.
func DefaultNamespace() *Namespace {
	return DefaultNamespaceInPartition("")
}

// DefaultNamespaceInPartition gives the definition of the default namespace
// of a partition. Each partition has a default namespace (ADR-0025).
func DefaultNamespaceInPartition(partition string) *Namespace {
	return &Namespace{
		Name:        acl.DefaultNamespaceName,
		Partition:   acl.NormalizePartition(partition),
		Description: DefaultNamespaceDescription,
	}
}

// Normalize makes the name lowercase, and gives the partition its normal
// form.
func (n *Namespace) Normalize() {
	n.Name = strings.ToLower(n.Name)
	n.Partition = acl.NormalizePartition(n.Partition)
}

// Verify gives an error when the definition is not valid. Call Normalize
// first.
func (n *Namespace) Verify() error {
	if err := acl.ValidateNamespaceName(n.Name); err != nil {
		return err
	}
	if n.Partition != "" {
		if err := acl.ValidatePartitionName(n.Partition); err != nil {
			return err
		}
	}
	if err := validateMetadata(n.Meta, false, nil); err != nil {
		return fmt.Errorf("invalid namespace meta: %w", err)
	}
	if n.ACLs == nil {
		return nil
	}
	if err := validateACLLinks("policy default", n.ACLs.PolicyDefaults); err != nil {
		return err
	}
	return validateACLLinks("role default", n.ACLs.RoleDefaults)
}

// errEmptyACLLink is the error for a link that has no ID and no name.
var errEmptyACLLink = errors.New("an ACL link needs an ID or a name") // semscope: allow(NASA-P10-06) a sentinel error

// validateACLLinks gives an error when a link has no ID and no name.
func validateACLLinks(what string, links []ACLLink) error {
	for i, l := range links {
		if l.ID == "" && l.Name == "" {
			return fmt.Errorf("%s %d: %w", what, i, errEmptyACLLink)
		}
	}
	return nil
}

// IsDeleted reports whether the namespace has a delete request.
func (n *Namespace) IsDeleted() bool {
	return n.DeletedAt != nil
}

// Clone gives a deep copy of n.
func (n *Namespace) Clone() *Namespace {
	if n == nil {
		return nil
	}
	c := *n
	c.Meta = maps.Clone(n.Meta)
	if n.DeletedAt != nil {
		t := *n.DeletedAt
		c.DeletedAt = &t
	}
	if n.ACLs != nil {
		c.ACLs = &NamespaceACLConfig{
			PolicyDefaults: append([]ACLLink(nil), n.ACLs.PolicyDefaults...),
			RoleDefaults:   append([]ACLLink(nil), n.ACLs.RoleDefaults...),
		}
	}
	return &c
}

// NamespaceUpsertRequest adds or replaces a namespace. The raft type is
// NamespaceUpsertRequestType.
type NamespaceUpsertRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Namespace is the new definition.
	Namespace Namespace

	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *NamespaceUpsertRequest) RequestDatacenter() string {
	return r.Datacenter
}

// NamespaceDeleteRequest removes a namespace. The raft type is
// NamespaceDeleteRequestType.
type NamespaceDeleteRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Name is the name of the namespace.
	Name string
	// Partition is the partition of the namespace. An empty value is the
	// default partition (ADR-0025).
	Partition string `json:",omitempty"`

	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *NamespaceDeleteRequest) RequestDatacenter() string {
	return r.Datacenter
}

// NamespaceOp is the operation of a NamespaceApplyRequest.
type NamespaceOp string

const (
	// NamespaceOpUpsert adds or replaces a namespace.
	NamespaceOpUpsert NamespaceOp = "upsert"
	// NamespaceOpDelete marks a namespace for delete. The leader then
	// deletes its data and the namespace (ADR-0024).
	NamespaceOpDelete NamespaceOp = "delete"
)

// NamespaceApplyRequest is the request of the RPC Namespace.Apply.
type NamespaceApplyRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Op is the operation.
	Op NamespaceOp
	// Namespace is the definition for an upsert. A delete uses only its
	// name.
	Namespace Namespace
	WriteRequest
}

// RequestDatacenter gives the target datacenter of the request.
func (r *NamespaceApplyRequest) RequestDatacenter() string {
	return r.Datacenter
}

// NamespaceSpecificRequest is the request of the RPC Namespace.Read.
type NamespaceSpecificRequest struct {
	// Datacenter is the target of the request.
	Datacenter string
	// Name is the name of the namespace.
	Name string
	// Partition is the partition of the namespace. An empty value is the
	// default partition (ADR-0025).
	Partition string `json:",omitempty"`
	QueryOptions
}

// RequestDatacenter gives the target datacenter of the request.
func (r *NamespaceSpecificRequest) RequestDatacenter() string {
	return r.Datacenter
}

// NamespaceResponse is the response of the RPC Namespace.Read. Namespace
// is nil when the namespace does not exist.
type NamespaceResponse struct {
	Namespace *Namespace
	QueryMeta
}

// NamespaceListResponse is the response of the RPC Namespace.List.
type NamespaceListResponse struct {
	Namespaces []*Namespace
	QueryMeta
}

// ValidateIntentionNamespace refuses an invalid namespace name in an
// intention. "" and "default" give the namespace default. The wildcard is
// valid only when wildcardOK is true (ADR-0024).
func ValidateIntentionNamespace(ns string, wildcardOK bool) error {
	ns = strings.ToLower(ns)
	switch {
	case ns == "" || ns == IntentionDefaultNamespace:
		return nil
	case ns == WildcardSpecifier && wildcardOK:
		return nil
	case ns == WildcardSpecifier:
		return errors.New("the wildcard namespace is not valid here")
	default:
		return acl.ValidateNamespaceName(ns)
	}
}
