// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/serf/serf"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/metadata"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// errNamespacesNotSupported is the error of a namespace create while a
// server of the datacenter cannot read the namespaces (ADR-0024).
var errNamespacesNotSupported = errors.New("each server of the datacenter must support namespaces before a namespace create") // semscope: allow(NASA-P10-06) sentinel error

// The metric names of the namespace endpoint.
const (
	metricNamespaceEndpoint = "namespace"
	metricNamespaceApply    = "apply"
	metricNamespaceRead     = "read"
	metricNamespaceList     = "list"
)

// Namespace is the RPC endpoint of the namespaces (ADR-0024).
type Namespace struct {
	srv    *Server
	logger *slog.Logger
}

// Apply adds, replaces or marks for delete a namespace. A write goes to the
// primary datacenter. A delete sets DeletedAt; the leader deletes the data
// of the namespace and then the namespace.
func (n *Namespace) Apply(args *structs.NamespaceApplyRequest, reply *structs.Namespace) error {
	if !n.srv.InPrimaryDatacenter() {
		args.Datacenter = n.srv.config.PrimaryDatacenter
	}
	if done, err := n.srv.ForwardRPC("Namespace.Apply", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricNamespaceEndpoint, metricNamespaceApply}, time.Now())

	// The state store refuses a namespace in a partition that does not
	// exist or has a delete request (ADR-0025).
	args.Namespace.Normalize()
	authz, err := n.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}
	if err := acl.NamespaceWriteAllowed(authz, args.Namespace.Partition, args.Namespace.Name); err != nil {
		return err
	}

	switch args.Op {
	case structs.NamespaceOpUpsert:
		return n.upsert(&args.Namespace, reply)
	case structs.NamespaceOpDelete:
		return n.markDeleted(args.Namespace.Partition, args.Namespace.Name)
	default:
		return fmt.Errorf("invalid namespace operation %q", args.Op)
	}
}

// upsert checks and writes the definition ns, and sets reply to the stored
// definition.
func (n *Namespace) upsert(ns, reply *structs.Namespace) error {
	assert.That(ns != nil && reply != nil, "upsert needs a namespace and a reply")
	if err := ns.Verify(); err != nil {
		return err
	}
	ns.DeletedAt = nil

	st := n.srv.fsm.State()
	_, existing, err := st.NamespaceGet(nil, ns.Partition, ns.Name)
	if err != nil {
		return err
	}
	if existing != nil && existing.IsDeleted() {
		return acl.ErrNamespaceBeingDeleted
	}
	isNew := existing == nil || existing.ModifyIndex == 0
	if isNew && ns.Name != acl.DefaultNamespaceName && !n.srv.serversSupportNamespaces() {
		return errNamespacesNotSupported
	}
	if linkErr := resolveNamespaceACLLinks(st, ns); linkErr != nil {
		return linkErr
	}
	if applyErr := n.raftApply(&structs.NamespaceUpsertRequest{Namespace: *ns}); applyErr != nil {
		return applyErr
	}
	_, stored, err := n.srv.fsm.State().NamespaceGet(nil, ns.Partition, ns.Name)
	if err != nil {
		return err
	}
	if stored != nil {
		*reply = *stored
	}
	return nil
}

// markDeleted sets DeletedAt of the namespace name in partition. It refuses
// the namespace default. A delete of a namespace that does not exist does
// nothing.
func (n *Namespace) markDeleted(partition, name string) error {
	if name == acl.DefaultNamespaceName || name == "" {
		return fmt.Errorf("cannot delete the namespace %q", acl.DefaultNamespaceName)
	}
	_, existing, err := n.srv.fsm.State().NamespaceGet(nil, partition, name)
	if err != nil || existing == nil || existing.IsDeleted() {
		return err
	}
	marked := existing.Clone()
	now := time.Now().UTC()
	marked.DeletedAt = &now
	return n.raftApply(&structs.NamespaceUpsertRequest{Namespace: *marked})
}

// raftApply writes the upsert request through raft.
func (n *Namespace) raftApply(req *structs.NamespaceUpsertRequest) error {
	resp, err := n.srv.raftApply(structs.NamespaceUpsertRequestType, req)
	if err != nil {
		return err
	}
	if respErr, ok := resp.(error); ok {
		return respErr
	}
	return nil
}

// Read gives the namespace with the name. The reply has a nil namespace
// when the namespace does not exist.
func (n *Namespace) Read(args *structs.NamespaceSpecificRequest, reply *structs.NamespaceResponse) error {
	if done, err := n.srv.ForwardRPC("Namespace.Read", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricNamespaceEndpoint, metricNamespaceRead}, time.Now())

	name := acl.NamespaceOrDefault(acl.NormalizeNamespace(args.Name))
	authz, err := n.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}
	if err := acl.NamespaceReadAllowed(authz, args.Partition, name); err != nil {
		return err
	}

	return n.srv.blockingQuery(&args.QueryOptions, &reply.QueryMeta,
		func(ws memdb.WatchSet, st *state.Store) error {
			index, ns, err := st.NamespaceGet(ws, args.Partition, name)
			if err != nil {
				return err
			}
			reply.Index, reply.Namespace = index, ns
			if ns == nil {
				return errNotFound
			}
			return nil
		})
}

// List gives the namespaces that the token can read. It sets
// ResultsFilteredByACLs when it removes a namespace.
func (n *Namespace) List(args *structs.DCSpecificRequest, reply *structs.NamespaceListResponse) error {
	if done, err := n.srv.ForwardRPC("Namespace.List", args, reply); done {
		return err
	}
	defer metrics.MeasureSince([]string{metricNamespaceEndpoint, metricNamespaceList}, time.Now())

	authz, err := n.srv.ResolveToken(args.Token)
	if err != nil {
		return err
	}

	return n.srv.blockingQuery(&args.QueryOptions, &reply.QueryMeta,
		func(ws memdb.WatchSet, st *state.Store) error {
			index, all, err := st.NamespaceList(ws, args.PartitionOrEmpty())
			if err != nil {
				return err
			}
			visible := make([]*structs.Namespace, 0, len(all))
			for _, ns := range all {
				if acl.NamespaceReadAllowed(authz, ns.Partition, ns.Name) == nil {
					visible = append(visible, ns)
				}
			}
			reply.Index, reply.Namespaces = index, visible
			reply.ResultsFilteredByACLs = len(visible) != len(all)
			return nil
		})
}

// resolveNamespaceACLLinks sets the ID and the name of each ACL default of
// ns. A link can name a policy or a role of the namespace or of default.
func resolveNamespaceACLLinks(st *state.Store, ns *structs.Namespace) error {
	if ns.ACLs == nil {
		return nil
	}
	for i := range ns.ACLs.PolicyDefaults {
		link, err := resolveNamespaceLink(st, ns.Partition, ns.Name, ns.ACLs.PolicyDefaults[i], false)
		if err != nil {
			return fmt.Errorf("policy default: %w", err)
		}
		ns.ACLs.PolicyDefaults[i] = link
	}
	for i := range ns.ACLs.RoleDefaults {
		link, err := resolveNamespaceLink(st, ns.Partition, ns.Name, ns.ACLs.RoleDefaults[i], true)
		if err != nil {
			return fmt.Errorf("role default: %w", err)
		}
		ns.ACLs.RoleDefaults[i] = link
	}
	return nil
}

// resolveNamespaceLink finds the target of one link by ID, or by name in the
// namespace and then in the namespace default of the partition.
func resolveNamespaceLink(st *state.Store, partition, nsName string, link structs.ACLLink, role bool) (structs.ACLLink, error) {
	nsMeta := acl.NewEnterpriseMetaWithPartition(partition, nsName)
	defaultMeta := acl.NewEnterpriseMetaWithPartition(partition, "")
	scopes := []*acl.EnterpriseMeta{&nsMeta, &defaultMeta}
	for _, scope := range scopes {
		id, name, err := lookupACLLinkTarget(st, link, role, scope)
		if err != nil {
			return structs.ACLLink{}, err
		}
		if id != "" {
			return structs.ACLLink{ID: id, Name: name}, nil
		}
	}
	return structs.ACLLink{}, fmt.Errorf("%w: no target for the link %q %q", acl.ErrNotFound, link.ID, link.Name)
}

// lookupACLLinkTarget finds the policy or the role of the link in the
// namespace of scope. It gives the ID and the name, or "" when there is no
// target.
func lookupACLLinkTarget(st *state.Store, link structs.ACLLink, role bool, scope *acl.EnterpriseMeta) (id, name string, err error) {
	if role {
		var r *structs.ACLRole
		if link.ID != "" {
			_, r, err = st.ACLRoleGetByID(nil, link.ID, scope)
		} else {
			_, r, err = st.ACLRoleGetByName(nil, link.Name, scope)
		}
		if err != nil || r == nil {
			return "", "", err
		}
		return r.ID, r.Name, nil
	}
	var p *structs.ACLPolicy
	if link.ID != "" {
		_, p, err = st.ACLPolicyGetByID(nil, link.ID, scope)
	} else {
		_, p, err = st.ACLPolicyGetByName(nil, link.Name, scope)
	}
	if err != nil || p == nil {
		return "", "", err
	}
	return p.ID, p.Name, nil
}

// serversSupportNamespaces reports whether each live server of the local
// datacenter has the serf tag ft_ns=1 (ADR-0024).
func (s *Server) serversSupportNamespaces() bool {
	return s.serversSupportFeature("ns")
}

// serversSupportFeature reports whether each live server of the local
// datacenter has the serf tag ft_<flag>=1.
func (s *Server) serversSupportFeature(flag string) bool {
	info := serversFeatureInfo{flag: flag, supported: true}
	s.router.CheckServers(s.config.Datacenter, info.update)
	return info.supported && info.found
}

// serversFeatureInfo collects the support of one feature of the servers.
type serversFeatureInfo struct {
	flag      string
	supported bool
	found     bool
}

// update adds one server. It stops the walk at the first server without
// the feature.
func (i *serversFeatureInfo) update(srv *metadata.Server) bool {
	if srv.Status != serf.StatusAlive && srv.Status != serf.StatusFailed {
		return true
	}
	i.found = true
	if srv.FeatureFlags[i.flag] == 1 {
		return true
	}
	i.supported = false
	return false
}
