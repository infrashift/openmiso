// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/logging"
)

// namespaceReplicationRoutineName is the name of the leader routine that
// copies the namespaces from the primary datacenter (ADR-0024).
const namespaceReplicationRoutineName = "namespace replication"

// errNamespaceReplicationFiltered is the error when the replication token
// cannot read each namespace. The replication deletes each namespace that
// is not in the list, so it does not use a partial list.
// namespacePluralNoun is the name of more than one namespace in the logs.
const namespacePluralNoun = "namespaces"

var errNamespaceReplicationFiltered = errors.New("the replication token cannot read each namespace: give it operator:read") // semscope: allow(NASA-P10-06) sentinel error

// NamespaceReplicator copies the namespaces of the primary datacenter into
// a secondary datacenter (ADR-0024).
type NamespaceReplicator struct {
	srv *Server
}

// SingularNoun gives the name of one replicated object.
func (r *NamespaceReplicator) SingularNoun() string { return "namespace" }

// PluralNoun gives the name of more than one replicated object.
func (r *NamespaceReplicator) PluralNoun() string { return namespacePluralNoun }

// MetricName gives the name of the metrics of the replicator.
func (r *NamespaceReplicator) MetricName() string { return "namespace" }

// FetchRemote reads the namespaces of the primary datacenter.
func (r *NamespaceReplicator) FetchRemote(lastRemoteIndex uint64) (count int, list interface{}, index uint64, err error) {
	req := structs.DCSpecificRequest{Datacenter: r.srv.config.PrimaryDatacenter}
	req.QueryOptions = r.srv.replicationQueryOptions(lastRemoteIndex)
	var resp structs.NamespaceListResponse
	if err := r.srv.RPC(context.Background(), "Namespace.List", &req, &resp); err != nil {
		return 0, nil, 0, err
	}
	if resp.ResultsFilteredByACLs {
		return 0, nil, 0, errNamespaceReplicationFiltered
	}
	return len(resp.Namespaces), resp.Namespaces, resp.Index, nil
}

// FetchLocal reads the namespaces of this datacenter.
func (r *NamespaceReplicator) FetchLocal() (count int, list interface{}, err error) {
	// The replication copies only the namespaces of the default partition
	// (ADR-0025).
	_, local, err := r.srv.fsm.State().NamespaceList(nil, "")
	if err != nil {
		return 0, nil, err
	}
	return len(local), local, nil
}

// DiffRemoteAndLocalState gives the deletions and the updates. A deletion
// is a local namespace that the primary datacenter does not have. An
// update is a remote namespace that is new here or that changed after
// lastRemoteIndex.
func (r *NamespaceReplicator) DiffRemoteAndLocalState(localRaw, remoteRaw interface{}, lastRemoteIndex uint64) (*IndexReplicatorDiff, error) {
	local, ok := localRaw.([]*structs.Namespace)
	if !ok {
		return nil, fmt.Errorf("invalid type for local namespaces: %T", localRaw)
	}
	remote, ok := remoteRaw.([]*structs.Namespace)
	if !ok {
		return nil, fmt.Errorf("invalid type for remote namespaces: %T", remoteRaw)
	}
	remoteByName := make(map[string]*structs.Namespace, len(remote))
	for _, ns := range remote {
		remoteByName[ns.Name] = ns
	}
	localNames := make(map[string]bool, len(local))
	var deletions, updates []*structs.Namespace
	for _, ns := range local {
		localNames[ns.Name] = true
		if _, ok := remoteByName[ns.Name]; !ok && ns.Name != acl.DefaultNamespaceName {
			deletions = append(deletions, ns)
		}
	}
	for _, ns := range remote {
		if !localNames[ns.Name] || ns.ModifyIndex > lastRemoteIndex {
			updates = append(updates, ns)
		}
	}
	sortNamespaces(deletions)
	sortNamespaces(updates)
	return &IndexReplicatorDiff{
		NumDeletions: len(deletions),
		Deletions:    deletions,
		NumUpdates:   len(updates),
		Updates:      updates,
	}, nil
}

// namespacesByName sorts namespaces by name.
type namespacesByName []*structs.Namespace

func (n namespacesByName) Len() int           { return len(n) }
func (n namespacesByName) Swap(i, j int)      { n[i], n[j] = n[j], n[i] }
func (n namespacesByName) Less(i, j int) bool { return n[i].Name < n[j].Name }

// sortNamespaces sorts the namespaces by name.
func sortNamespaces(list []*structs.Namespace) {
	sort.Sort(namespacesByName(list))
}

// PerformDeletions removes the local namespaces that the primary
// datacenter deleted. A namespace that still has data in this datacenter
// gets a delete request. The delete routine of this datacenter then
// deletes the data, and a later replication round deletes the namespace.
func (r *NamespaceReplicator) PerformDeletions(ctx context.Context, deletionsRaw interface{}) (exit bool, err error) {
	deletions, ok := deletionsRaw.([]*structs.Namespace)
	if !ok {
		return false, fmt.Errorf("invalid type for namespace deletions: %T", deletionsRaw)
	}
	ticker := time.NewTicker(time.Second / time.Duration(r.srv.config.ConfigReplicationApplyLimit))
	defer ticker.Stop()
	for i, ns := range deletions {
		if err := r.deleteOrMark(ns); err != nil {
			return false, err
		}
		if i < len(deletions)-1 && waitTick(ctx, ticker) {
			return true, nil
		}
	}
	return false, nil
}

// deleteOrMark deletes the local namespace ns when no data of it stays.
// Else it marks ns for delete.
func (r *NamespaceReplicator) deleteOrMark(ns *structs.Namespace) error {
	entMeta := structs.NewEnterpriseMetaInDefaultPartition(ns.Name)
	hasData, err := namespaceHasData(r.srv.fsm.State(), nil, &entMeta)
	if err != nil {
		return err
	}
	if !hasData {
		_, err = r.srv.leaderRaftApply("Namespace.Delete", structs.NamespaceDeleteRequestType, &structs.NamespaceDeleteRequest{Name: ns.Name})
		return err
	}
	if ns.IsDeleted() {
		return nil
	}
	marked := ns.Clone()
	now := time.Now().UTC()
	marked.DeletedAt = &now
	_, err = r.srv.leaderRaftApply("Namespace.Apply", structs.NamespaceUpsertRequestType, &structs.NamespaceUpsertRequest{Namespace: *marked})
	return err
}

// PerformUpdates writes the namespaces of the primary datacenter.
func (r *NamespaceReplicator) PerformUpdates(ctx context.Context, updatesRaw interface{}) (exit bool, err error) {
	updates, ok := updatesRaw.([]*structs.Namespace)
	if !ok {
		return false, fmt.Errorf("invalid type for namespace updates: %T", updatesRaw)
	}
	ticker := time.NewTicker(time.Second / time.Duration(r.srv.config.ConfigReplicationApplyLimit))
	defer ticker.Stop()
	for i, ns := range updates {
		req := &structs.NamespaceUpsertRequest{Namespace: *ns}
		if _, err := r.srv.leaderRaftApply("Namespace.Apply", structs.NamespaceUpsertRequestType, req); err != nil {
			return false, err
		}
		if i < len(updates)-1 && waitTick(ctx, ticker) {
			return true, nil
		}
	}
	return false, nil
}

// waitTick waits for the next tick. It gives true when ctx ends first.
func waitTick(ctx context.Context, ticker *time.Ticker) bool {
	select {
	case <-ctx.Done():
		return true
	case <-ticker.C:
		return false
	}
}

// namespaceHasData reports whether data of the namespace of entMeta stays
// in the state store: catalog, session, KV, config entry or ACL data. When
// ws is not nil, it gets the watches of the config entry and ACL data.
func namespaceHasData(st *state.Store, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (bool, error) {
	ops, err := namespaceDataOps(st, entMeta)
	if err != nil || len(ops) > 0 {
		return len(ops) > 0, err
	}
	_, entries, err := st.ConfigEntries(ws, entMeta)
	if err != nil || len(entries) > 0 {
		return len(entries) > 0, err
	}
	_, tokens, err := st.ACLTokenListWithParameters(ws, &state.ACLTokenListParameters{Local: true, Global: true, EnterpriseMeta: entMeta})
	if err != nil || len(tokens) > 0 {
		return len(tokens) > 0, err
	}
	_, policies, err := st.ACLPolicyList(ws, entMeta)
	if err != nil || len(policies) > 0 {
		return len(policies) > 0, err
	}
	_, roles, err := st.ACLRoleList(ws, "", entMeta)
	if err != nil || len(roles) > 0 {
		return len(roles) > 0, err
	}
	_, methods, err := st.ACLAuthMethodList(ws, entMeta)
	if err != nil || len(methods) > 0 {
		return len(methods) > 0, err
	}
	_, rules, err := st.ACLBindingRuleList(ws, "", entMeta)
	return len(rules) > 0, err
}

// replicationQueryOptions gives the options of a stale read in the primary
// datacenter with the replication token.
func (s *Server) replicationQueryOptions(minIndex uint64) structs.QueryOptions {
	opts := structs.QueryOptions{AllowStale: true, MinQueryIndex: minIndex}
	opts.SetTokenSecret(s.tokens.ReplicationToken())
	return opts
}

// startNamespaceReplication starts the namespace replication in a
// secondary datacenter.
func (s *Server) startNamespaceReplication(ctx context.Context) {
	if s.config.PrimaryDatacenter == "" || s.config.PrimaryDatacenter == s.config.Datacenter {
		return
	}
	if err := s.leaderRoutineManager.Start(ctx, namespaceReplicationRoutineName, s.namespaceReplicator.Run); err != nil {
		s.loggers.Named(logging.Namespace).Error("cannot start the namespace replication", "error", err)
	}
}

// stopNamespaceReplication stops the namespace replication. It does
// nothing when the replication does not run.
func (s *Server) stopNamespaceReplication() {
	s.leaderRoutineManager.Stop(namespaceReplicationRoutineName)
}
