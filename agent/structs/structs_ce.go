// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"strings"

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
// config entry replication read: each namespace of the default partition.
// The replication copies only the default partition (ADR-0024, ADR-0025).
func ReplicationEnterpriseMeta() *acl.EnterpriseMeta {
	return WildcardEnterpriseMetaInDefaultPartition()
}

// WildcardEnterpriseMetaInDefaultPartition gives the data that matches all
// namespaces of the default partition.
func WildcardEnterpriseMetaInDefaultPartition() *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{Namespace: acl.WildcardName}
}

// DefaultEnterpriseMetaInDefaultPartition gives the data of the default
// namespace.
func DefaultEnterpriseMetaInDefaultPartition() *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{}
}

// DefaultEnterpriseMetaInPartition gives the data of the default namespace
// of a partition.
func DefaultEnterpriseMetaInPartition(partition string) *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{Partition: acl.NormalizePartition(partition)}
}

// WildcardEnterpriseMetaInPartition gives the data that matches all
// namespaces of a partition.
func WildcardEnterpriseMetaInPartition(partition string) *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{Partition: acl.NormalizePartition(partition), Namespace: acl.WildcardName}
}

// NewEnterpriseMetaWithPartition gives the data of a namespace in a
// partition.
func NewEnterpriseMetaWithPartition(partition, namespace string) acl.EnterpriseMeta {
	return acl.NewEnterpriseMetaWithPartition(partition, namespace)
}

// NodeEnterpriseMetaInPartition gives the data of a node in a partition.
// Nodes are in the default namespace.
func NodeEnterpriseMetaInPartition(partition string) *acl.EnterpriseMeta {
	return &acl.EnterpriseMeta{Partition: acl.NormalizePartition(partition)}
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
	ctx.Partition = acl.NormalizePartition(n.Partition)
}

// OverridePartition sets the partition of the node. The partition gets its
// normal form.
func (n *Node) OverridePartition(partition string) {
	n.Partition = acl.NormalizePartition(partition)
}

// FillAuthzContext sets the partition of the node of the coordinate in ctx
// (ADR-0025). The nodes are in the default namespace.
func (c *Coordinate) FillAuthzContext(ctx *acl.AuthorizerContext) {
	c.GetEnterpriseMeta().FillAuthzContext(ctx)
}

// FillAuthzContext sets the peer and the partition of the node in ctx
// (ADR-0025). The nodes are in the default namespace.
func (n *NodeInfo) FillAuthzContext(ctx *acl.AuthorizerContext) {
	if ctx == nil {
		return
	}
	ctx.Peer = n.PeerName
	n.GetEnterpriseMeta().FillAuthzContext(ctx)
}

// FillAuthzContext sets the namespace of the key in ctx (ADR-0024).
func (d *DirEntry) FillAuthzContext(ctx *acl.AuthorizerContext) {
	d.EnterpriseMeta.FillAuthzContext(ctx)
}

// FillAuthzContext sets the partition of the node in ctx (ADR-0025). The
// nodes are in the default namespace. The service and the checks of the
// request have their own context.
func (r *RegisterRequest) FillAuthzContext(ctx *acl.AuthorizerContext) {
	NodeEnterpriseMetaInPartition(r.PartitionOrEmpty()).FillAuthzContext(ctx)
}

func (_ *RegisterRequest) GetEnterpriseMeta() *acl.EnterpriseMeta {
	return nil
}

// FillAuthzContext sets the partition of the node in ctx (ADR-0025).
func (op *TxnNodeOp) FillAuthzContext(ctx *acl.AuthorizerContext) {
	op.Node.FillAuthzContext(ctx)
}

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

// namespaceSeparator separates the namespace and the value in the string
// form of an ID or a name (ADR-0024).
const namespaceSeparator = "/"

// NamespacedString gives the string form of value in the namespace of
// entMeta (ADR-0024):
//   - outside the default namespace: "<namespace>/<value>";
//   - in the default namespace: value, or "default/<value>" when value has
//     a "/". So ParseNamespacedString can always read the form back.
//
// The form in the default namespace stays the form of Consul 1.16 for each
// value without a "/".
func NamespacedString(value string, entMeta *acl.EnterpriseMeta) string {
	ns := entMeta.NamespaceOrEmpty()
	if ns == "" && !strings.Contains(value, namespaceSeparator) {
		return value
	}
	return acl.NamespaceOrDefault(ns) + namespaceSeparator + value
}

// ParseNamespacedString reads the form of NamespacedString. A prefix
// before the first "/" is the namespace only when it is a valid namespace
// name or the wildcard. Else the whole input is the value in the default
// namespace.
func ParseNamespacedString(input string) (string, *acl.EnterpriseMeta) {
	prefix, value, found := strings.Cut(input, namespaceSeparator)
	if !found || (prefix != WildcardSpecifier && acl.ValidateNamespaceName(prefix) != nil) {
		return input, DefaultEnterpriseMetaInDefaultPartition()
	}
	entMeta := NewEnterpriseMetaInDefaultPartition(acl.NormalizeNamespace(prefix))
	return value, &entMeta
}

// ServiceIDString gives the string form of the service ID id in the
// namespace of entMeta. ParseServiceIDString reads it.
func ServiceIDString(id string, entMeta *acl.EnterpriseMeta) string {
	return NamespacedString(id, entMeta)
}

// ParseServiceIDString reads the form of ServiceIDString.
func ParseServiceIDString(input string) (string, *acl.EnterpriseMeta) {
	return ParseNamespacedString(input)
}

// String gives the ID, with the namespace in front of it when the
// namespace is not default: "team-a/web" (ADR-0024). Use it only for logs
// and errors. Use ServiceIDString for a form that a parser reads.
func (sid ServiceID) String() string {
	if ns := sid.NamespaceOrEmpty(); ns != "" {
		return ns + "/" + sid.ID
	}
	return sid.ID
}

// ServiceIDFromString reads the form of ServiceIDString.
func ServiceIDFromString(input string) ServiceID {
	id, entMeta := ParseServiceIDString(input)
	return ServiceID{ID: id, EnterpriseMeta: *entMeta}
}

// ParseServiceNameString reads the form of ServiceName.String.
func ParseServiceNameString(input string) (string, *acl.EnterpriseMeta) {
	return ParseNamespacedString(input)
}

// String gives the name in the form of NamespacedString. Peering sends this
// form to the peers (ADR-0024).
func (n ServiceName) String() string {
	return NamespacedString(n.Name, &n.EnterpriseMeta)
}

// ServiceNameFromString reads the form of ServiceName.String.
func ServiceNameFromString(input string) ServiceName {
	name, entMeta := ParseServiceNameString(input)
	return ServiceName{Name: name, EnterpriseMeta: *entMeta}
}

// Less implements sort.Interface. It sorts by namespace, then by name.
func (s ServiceList) Less(i, j int) bool {
	a, b := s[i], s[j]
	if nsA, nsB := a.NamespaceOrDefault(), b.NamespaceOrDefault(); nsA != nsB {
		return nsA < nsB
	}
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
	return Identity{ID: s.Node, EnterpriseMeta: *NodeEnterpriseMetaInPartition(s.PartitionOrDefault())}
}

type EnterpriseServiceUsage struct{}
