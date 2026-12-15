// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/types"
)

// Each helper below gives a new value. The callers can change the value, so
// the helpers do not share one package value (ADR-0024).

// NewEnterpriseMetaInDefaultPartition gives the data of a namespace.
func NewEnterpriseMetaInDefaultPartition(namespace string) acl.EnterpriseMeta {
	return acl.NewEnterpriseMetaWithPartition("", namespace)
}

// ReplicationEnterpriseMeta gives the data that the ACL replication and the
// config entry replication read: each namespace (ADR-0024).
func ReplicationEnterpriseMeta() *acl.EnterpriseMeta {
	return acl.WildcardEnterpriseMeta()
}

// WildcardEnterpriseMetaInDefaultPartition gives the data that matches all
// namespaces.
func WildcardEnterpriseMetaInDefaultPartition() *acl.EnterpriseMeta {
	return acl.WildcardEnterpriseMeta()
}

// DefaultEnterpriseMetaInDefaultPartition gives the data of the default
// namespace.
func DefaultEnterpriseMetaInDefaultPartition() *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{}
}

// DefaultEnterpriseMetaInPartition gives the data of the default namespace.
// OpenMiso has only the default partition.
func DefaultEnterpriseMetaInPartition(_ string) *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{}
}

// WildcardEnterpriseMetaInPartition gives the data that matches all
// namespaces. OpenMiso has only the default partition.
func WildcardEnterpriseMetaInPartition(_ string) *acl.EnterpriseMeta {
	return acl.WildcardEnterpriseMeta()
}

// NewEnterpriseMetaWithPartition gives the data of a namespace. OpenMiso has
// only the default partition.
func NewEnterpriseMetaWithPartition(partition, namespace string) acl.EnterpriseMeta {
	return acl.NewEnterpriseMetaWithPartition(partition, namespace)
}

// NodeEnterpriseMetaInPartition gives the data of a node. Nodes are in the
// default namespace.
func NodeEnterpriseMetaInPartition(_ string) *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{}
}

// NodeEnterpriseMetaInDefaultPartition gives the data of a node. Nodes are
// in the default namespace.
func NodeEnterpriseMetaInDefaultPartition() *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{}
}

func (n *Node) FillAuthzContext(ctx *acl.AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Peer = n.PeerName
}

func (n *Node) OverridePartition(_ string) {
	n.Partition = ""
}

func (_ *Coordinate) FillAuthzContext(_ *acl.AuthorizerContext) {}

func (n *NodeInfo) FillAuthzContext(ctx *acl.AuthorizerContext) {
	ctx.Peer = n.PeerName
}

// FillAuthzContext sets the namespace of the key in ctx (ADR-0024).
func (d *DirEntry) FillAuthzContext(ctx *acl.AuthorizerContext) {
	d.EnterpriseMeta.FillAuthzContext(ctx)
}

// FillAuthzContext does nothing. The data of the request is the data of a
// node, and the nodes are not in a namespace. The service and the checks
// of the request have their own namespace.
func (_ *RegisterRequest) FillAuthzContext(_ *acl.AuthorizerContext) {}

func (_ *RegisterRequest) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return nil
}

// FillAuthzContext does nothing, because the nodes are not in a namespace.
func (op *TxnNodeOp) FillAuthzContext(ctx *acl.AuthorizerContext) {}

// FillAuthzContext sets the namespace of the service in ctx (ADR-0024).
func (op *TxnServiceOp) FillAuthzContext(ctx *acl.AuthorizerContext) {
	op.Service.FillAuthzContext(ctx)
}

// FillAuthzContext sets the namespace of the check in ctx (ADR-0024).
func (op *TxnCheckOp) FillAuthzContext(ctx *acl.AuthorizerContext) {
	op.Check.FillAuthzContext(ctx)
}

func NodeNameString(node string, _ *acl.EnterpriseMeta) string {
	return node
}

func ServiceIDString(id string, _ *acl.EnterpriseMeta) string {
	return id
}

func ParseServiceIDString(input string) (string, *acl.EnterpriseMeta) {
	return input, DefaultEnterpriseMetaInDefaultPartition()
}

// String gives the ID, with the namespace in front of it when the
// namespace is not default: "team-a/web" (ADR-0024). Use it only for logs
// and errors. ParseServiceIDString does not read this form.
func (sid ServiceID) String() string {
	if ns := sid.NamespaceOrEmpty(); ns != "" {
		return ns + "/" + sid.ID
	}
	return sid.ID
}

func ServiceIDFromString(input string) ServiceID {
	id, _ := ParseServiceIDString(input)
	return ServiceID{ID: id}
}

func ParseServiceNameString(input string) (string, *acl.EnterpriseMeta) {
	return input, DefaultEnterpriseMetaInDefaultPartition()
}

func (n ServiceName) String() string {
	return n.Name
}

func ServiceNameFromString(input string) ServiceName {
	id, _ := ParseServiceNameString(input)
	return ServiceName{Name: id}
}

// Less implements sort.Interface.
func (s ServiceList) Less(i, j int) bool {
	a, b := s[i], s[j]
	return a.Name < b.Name
}

// String gives the ID, with the namespace in front of it when the
// namespace is not default (ADR-0024). Use it only for logs and errors.
func (cid CheckID) String() string {
	if ns := cid.NamespaceOrEmpty(); ns != "" {
		return ns + "/" + string(cid.ID)
	}
	return string(cid.ID)
}

func (_ *HealthCheck) Validate() error {
	return nil
}

func enterpriseRequestType(m MessageType) (string, bool) {
	return "", false
}

// CheckIDs returns the IDs for all checks associated with a session, regardless of type
func (s *Session) CheckIDs() []types.CheckID {
	// Merge all check IDs into a single slice, since they will be handled the same way
	checks := make([]types.CheckID, 0, len(s.Checks)+len(s.NodeChecks)+len(s.ServiceChecks))
	checks = append(checks, s.Checks...)

	for _, c := range s.NodeChecks {
		checks = append(checks, types.CheckID(c))
	}

	for _, c := range s.ServiceChecks {
		checks = append(checks, types.CheckID(c.ID))
	}
	return checks
}

// NamespacedCheckIDs gives each check of the session with its namespace
// (ADR-0024). The node checks and the checks of the old Checks field are in
// the default namespace. A service check without a namespace is in the
// namespace of the session.
func (s *Session) NamespacedCheckIDs() []CheckID {
	checks := make([]CheckID, 0, len(s.Checks)+len(s.NodeChecks)+len(s.ServiceChecks))
	for _, c := range s.Checks {
		checks = append(checks, CheckID{ID: c})
	}
	for _, c := range s.NodeChecks {
		checks = append(checks, CheckID{ID: types.CheckID(c)})
	}
	for _, c := range s.ServiceChecks {
		ns := c.Namespace
		if ns == "" {
			ns = s.NamespaceOrEmpty()
		}
		checks = append(checks, CheckID{
			ID:             types.CheckID(c.ID),
			EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("", ns),
		})
	}
	return checks
}

func (t *Intention) HasWildcardSource() bool {
	return t.SourceName == WildcardSpecifier
}

func (t *Intention) HasWildcardDestination() bool {
	return t.DestinationName == WildcardSpecifier
}

func (s *ServiceNode) NodeIdentity() Identity {
	return Identity{ID: s.Node}
}

type EnterpriseServiceUsage struct{}
