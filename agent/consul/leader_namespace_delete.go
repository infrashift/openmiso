// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/hashicorp/go-memdb"
	"golang.org/x/time/rate"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/logging"
)

const (
	// namespaceDeletionRoutineName is the name of the leader routine that
	// deletes the namespaces with a delete request (ADR-0024).
	namespaceDeletionRoutineName = "namespace deferred deletion"
	// namespaceDeleteBatchSize is the maximum number of objects that one
	// raft write of the routine deletes.
	namespaceDeleteBatchSize = 128
	// namespaceDeleteRetryWait is the time that the routine waits when it
	// cannot delete more data.
	namespaceDeleteRetryWait = 10 * time.Second
)

// errNoNamespaceDeleteProgress tells the routine that a step deleted
// nothing, but data stays.
var errNoNamespaceDeleteProgress = errors.New("no data of the namespace could be deleted") // semscope: allow(NASA-P10-06) sentinel error

// startTenancyDeferredDeletion starts the routine that deletes the data of
// each namespace with a delete request, and then the namespace.
func (s *Server) startTenancyDeferredDeletion(ctx context.Context) {
	if err := s.leaderRoutineManager.Start(ctx, namespaceDeletionRoutineName, s.runNamespaceDeletions); err != nil {
		s.loggers.Named(logging.Namespace).Error("cannot start the namespace delete routine", "error", err)
	}
}

// stopTenancyDeferredDeletion stops the routine.
func (s *Server) stopTenancyDeferredDeletion() {
	s.leaderRoutineManager.Stop(namespaceDeletionRoutineName)
}

// runNamespaceDeletions finds the namespaces with a delete request and
// deletes their data, table by table. Each raft write deletes at most
// namespaceDeleteBatchSize objects. A new leader continues the work,
// because DeletedAt is in the state.
func (s *Server) runNamespaceDeletions(ctx context.Context) error {
	logger := s.loggers.Named(logging.Namespace)
	limiter := rate.NewLimiter(defaultDeletionApplyRate, int(defaultDeletionApplyRate))
	for ctx.Err() == nil {
		ws := memdb.NewWatchSet()
		st := s.fsm.State()
		_, all, err := st.NamespaceList(ws, acl.WildcardPartitionName)
		if err != nil {
			logger.Warn("cannot list the namespaces", "error", err)
			waitOrDone(ctx, namespaceDeleteRetryWait)
			continue
		}
		pending, progress, err := s.namespaceDeletionRound(ctx, logger, limiter, all, ws)
		if err != nil {
			return err
		}
		partPending, partProgress, err := s.partitionDeletionRound(ctx, limiter, ws)
		if err != nil {
			return err
		}
		ws.Add(st.AbandonCh())
		if err := waitForDeletionWork(ctx, ws, pending || partPending, progress || partProgress); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// waitForDeletionWork waits before the next round of the delete routine.
// Without pending work, it waits for a change of ws. When a round made no
// progress, it waits for a change of ws or for namespaceDeleteRetryWait.
// It gives an error only at the end of ctx.
func waitForDeletionWork(ctx context.Context, ws memdb.WatchSet, pending, progress bool) error {
	switch {
	case !pending:
		return ws.WatchCtx(ctx)
	case !progress:
		watchCtx, cancel := context.WithTimeout(ctx, namespaceDeleteRetryWait)
		watchErr := ws.WatchCtx(watchCtx) // A timeout starts the next round.
		cancel()
		if watchErr != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// namespaceDeletionRound does one delete step for each namespace with a
// delete request. pending is true when such a namespace exists. progress
// is true when a step deleted data. err is the error of the end of ctx.
// When a step cannot delete data, ws gets the watches of the data of the
// namespace. Then a change of that data starts the next round.
func (s *Server) namespaceDeletionRound(ctx context.Context, logger *slog.Logger, limiter *rate.Limiter, all []*structs.Namespace, ws memdb.WatchSet) (pending, progress bool, err error) {
	for _, ns := range all {
		if !ns.IsDeleted() {
			continue
		}
		pending = true
		if err := limiter.Wait(ctx); err != nil {
			return pending, progress, err
		}
		stepErr := s.namespaceDeleteStep(ctx, ns.Partition, ns.Name)
		switch {
		case stepErr == nil:
			progress = true
		case !errors.Is(stepErr, errNoNamespaceDeleteProgress):
			logger.Warn("cannot delete the data of the namespace", "partition", ns.Partition, "namespace", ns.Name, "error", stepErr)
		default:
			entMeta := acl.NewEnterpriseMetaWithPartition(ns.Partition, ns.Name)
			if _, watchErr := namespaceHasData(s.fsm.State(), ws, &entMeta); watchErr != nil {
				logger.Warn("cannot watch the data of the namespace", "namespace", ns.Name, "error", watchErr)
			}
		}
	}
	return pending, progress, nil
}

// waitOrDone waits for d, or until the end of ctx.
func waitOrDone(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// namespaceDeleteStep does one raft write for the namespace name of the
// partition. It deletes the data of the namespace first (see
// tenancyDataStep), and last the namespace. A secondary datacenter deletes
// only its own data: the primary datacenter owns the config entries and
// the global ACL data. A secondary datacenter deletes the namespace after
// the primary datacenter deleted it. Only the primary datacenter has
// partitions other than default.
func (s *Server) namespaceDeleteStep(ctx context.Context, partition, name string) error {
	st := s.fsm.State()
	entMeta := acl.NewEnterpriseMetaWithPartition(partition, name)
	primary := s.InPrimaryDatacenter()

	if done, err := s.tenancyDataStep(st, &entMeta, primary); done || err != nil {
		return err
	}
	if !primary {
		return s.deleteReplicatedNamespace(ctx, st, name)
	}
	_, err := s.raftApply(structs.NamespaceDeleteRequestType, &structs.NamespaceDeleteRequest{Name: name, Partition: partition})
	if err == nil {
		s.loggers.Named(logging.Namespace).Info("deleted the namespace", "partition", partition, "namespace", name)
	}
	return err
}

// tenancyDataStep does one raft write for the data of the namespace of
// entMeta. It deletes the catalog, session and KV data first, then the
// config entries, then the ACL data. done is true when it applied a write.
// A secondary datacenter does not delete the config entries and the global
// ACL data.
func (s *Server) tenancyDataStep(st *state.Store, entMeta *acl.EnterpriseMeta, primary bool) (done bool, err error) {
	ops, err := namespaceDataOps(st, entMeta)
	if err != nil {
		return false, err
	}
	if len(ops) > 0 {
		return true, s.applyNamespaceTxn(ops)
	}
	if primary {
		if cfgDone, cfgErr := s.deleteNamespaceConfigEntry(st, entMeta); cfgDone || cfgErr != nil {
			return cfgDone, cfgErr
		}
	}
	return s.deleteNamespaceACLData(st, entMeta, primary)
}

// deleteReplicatedNamespace deletes the namespace name in a secondary
// datacenter when no data of it stays, and the primary datacenter does not
// have it. Else it gives errNoNamespaceDeleteProgress.
func (s *Server) deleteReplicatedNamespace(ctx context.Context, st *state.Store, name string) error {
	entMeta := structs.NewEnterpriseMetaInDefaultPartition(name)
	hasData, err := namespaceHasData(st, nil, &entMeta)
	if err != nil || hasData {
		return errors.Join(err, errNoNamespaceDeleteProgress)
	}
	req := structs.NamespaceSpecificRequest{Datacenter: s.config.PrimaryDatacenter, Name: name}
	req.QueryOptions = s.replicationQueryOptions(0)
	var resp structs.NamespaceResponse
	if rpcErr := s.RPC(ctx, "Namespace.Read", &req, &resp); rpcErr != nil {
		return rpcErr
	}
	if resp.Namespace != nil {
		return errNoNamespaceDeleteProgress
	}
	_, err = s.raftApply(structs.NamespaceDeleteRequestType, &structs.NamespaceDeleteRequest{Name: name})
	return err
}

// applyNamespaceTxn applies the delete operations in one transaction.
func (s *Server) applyNamespaceTxn(ops structs.TxnOps) error {
	resp, err := s.raftApply(structs.TxnRequestType, &structs.TxnRequest{Ops: ops})
	if err != nil {
		return err
	}
	txnResp, ok := resp.(structs.TxnResponse)
	if !ok {
		return fmt.Errorf("unexpected return type %T", resp)
	}
	if len(txnResp.Errors) > 0 {
		return fmt.Errorf("delete transaction: %s", txnResp.Errors[0].What)
	}
	return nil
}

// namespaceDataOps gives at most namespaceDeleteBatchSize delete
// operations for the services, checks, sessions and KV entries of the
// namespace of entMeta. It includes the data that peers imported.
func namespaceDataOps(st *state.Store, entMeta *acl.EnterpriseMeta) (structs.TxnOps, error) {
	ops := make(structs.TxnOps, 0, namespaceDeleteBatchSize)
	peers, err := namespacePeerNames(st, entMeta.PartitionOrDefault())
	if err != nil {
		return nil, err
	}
	for _, peer := range peers {
		_, nodes, err := st.ServiceDump(nil, "", false, entMeta, peer)
		if err != nil {
			return nil, err
		}
		for _, csn := range nodes {
			if len(ops) >= namespaceDeleteBatchSize {
				return ops, nil
			}
			ops = append(ops, &structs.TxnOp{Service: &structs.TxnServiceOp{
				Verb: api.ServiceDelete, Node: csn.Node.Node, Service: *csn.Service,
			}})
		}
	}
	if len(ops) > 0 {
		return ops, nil
	}
	return namespaceCheckSessionKVOps(st, entMeta, ops)
}

// namespacePeerNames gives "" for the local data and the name of each
// peer of the partition.
func namespacePeerNames(st *state.Store, partition string) ([]string, error) {
	_, peerings, err := st.PeeringList(nil, *structs.NodeEnterpriseMetaInPartition(partition))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(peerings)+1)
	names = append(names, "")
	for _, p := range peerings {
		names = append(names, p.Name)
	}
	return names, nil
}

// namespaceCheckSessionKVOps appends to ops the delete operations of the
// checks without a service, the sessions and the KV entries.
func namespaceCheckSessionKVOps(st *state.Store, entMeta *acl.EnterpriseMeta, ops structs.TxnOps) (structs.TxnOps, error) {
	_, checks, err := st.ChecksInState(nil, api.HealthAny, entMeta, "")
	if err != nil {
		return nil, err
	}
	for _, chk := range checks {
		if len(ops) >= namespaceDeleteBatchSize {
			return ops, nil
		}
		ops = append(ops, &structs.TxnOp{Check: &structs.TxnCheckOp{Verb: api.CheckDelete, Check: *chk}})
	}
	_, sessions, err := st.SessionList(nil, entMeta)
	if err != nil {
		return nil, err
	}
	for _, sess := range sessions {
		if len(ops) >= namespaceDeleteBatchSize {
			return ops, nil
		}
		ops = append(ops, &structs.TxnOp{Session: &structs.TxnSessionOp{Verb: api.SessionDelete, Session: *sess}})
	}
	_, entries, err := st.KVSList(nil, "", entMeta)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if len(ops) >= namespaceDeleteBatchSize {
			return ops, nil
		}
		ops = append(ops, &structs.TxnOp{KV: &structs.TxnKVOp{
			Verb: api.KVDelete, DirEnt: structs.DirEntry{Key: e.Key, EnterpriseMeta: e.EnterpriseMeta},
		}})
	}
	return ops, nil
}

// configEntryDeleteRank gives the order of the config entry deletes. An
// entry that uses other entries comes first, so that each delete keeps
// the discovery chains valid.
func configEntryDeleteRank(kind string) int {
	switch kind {
	case structs.ServiceIntentions:
		return 0
	case structs.IngressGateway, structs.TerminatingGateway, structs.APIGateway,
		structs.HTTPRoute, structs.TCPRoute, structs.BoundAPIGateway:
		return 1
	case structs.ServiceRouter:
		return 2
	case structs.ServiceSplitter:
		return 3
	case structs.ServiceResolver:
		return 4
	case structs.ServiceDefaults:
		return 5
	default:
		return 6
	}
}

// sortConfigEntriesForDelete sorts the entries by configEntryDeleteRank.
// Entries with the same rank keep their order.
func sortConfigEntriesForDelete(entries []structs.ConfigEntry) {
	sort.Stable(configEntriesByDeleteRank(entries))
}

// configEntriesByDeleteRank sorts config entries by configEntryDeleteRank.
type configEntriesByDeleteRank []structs.ConfigEntry

func (c configEntriesByDeleteRank) Len() int      { return len(c) }
func (c configEntriesByDeleteRank) Swap(i, j int) { c[i], c[j] = c[j], c[i] }
func (c configEntriesByDeleteRank) Less(i, j int) bool {
	return configEntryDeleteRank(c[i].GetKind()) < configEntryDeleteRank(c[j].GetKind())
}

// deleteNamespaceConfigEntry deletes one config entry of the namespace of
// entMeta. done is true when it deleted an entry. When each delete fails,
// it gives the first error.
func (s *Server) deleteNamespaceConfigEntry(st *state.Store, entMeta *acl.EnterpriseMeta) (done bool, err error) {
	_, entries, err := st.ConfigEntries(nil, entMeta)
	if err != nil || len(entries) == 0 {
		return false, err
	}
	sortConfigEntriesForDelete(entries)
	var firstErr error
	for _, entry := range entries {
		req := &structs.ConfigEntryRequest{Op: structs.ConfigEntryDelete, Entry: entry}
		resp, applyErr := s.raftApply(structs.ConfigEntryRequestType, req)
		if applyErr == nil {
			if respErr, ok := resp.(error); ok {
				applyErr = respErr
			}
		}
		if applyErr == nil {
			return true, nil
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("config entry %s %q: %w", entry.GetKind(), entry.GetName(), applyErr)
		}
	}
	return false, firstErr
}

// deleteNamespaceACLData deletes one batch of the ACL data of the
// namespace of entMeta. The order is: the tokens, the binding rules, the
// auth methods, the roles and the policies. A secondary datacenter deletes only
// its local tokens. done is true when it applied a delete.
func (s *Server) deleteNamespaceACLData(st *state.Store, entMeta *acl.EnterpriseMeta, primary bool) (done bool, err error) {
	_, tokens, err := st.ACLTokenListWithParameters(nil, &state.ACLTokenListParameters{
		Local: true, Global: primary, EnterpriseMeta: entMeta,
	})
	if err != nil {
		return false, err
	}
	if ids := tokenIDs(tokens); len(ids) > 0 {
		return true, s.raftApplyDelete(structs.ACLTokenDeleteRequestType, &structs.ACLTokenBatchDeleteRequest{TokenIDs: ids})
	}
	if !primary {
		return false, nil
	}
	_, rules, err := st.ACLBindingRuleList(nil, "", entMeta)
	if err != nil {
		return false, err
	}
	if ids := bindingRuleIDs(rules); len(ids) > 0 {
		return true, s.raftApplyDelete(structs.ACLBindingRuleDeleteRequestType, &structs.ACLBindingRuleBatchDeleteRequest{BindingRuleIDs: ids})
	}
	_, methods, err := st.ACLAuthMethodList(nil, entMeta)
	if err != nil {
		return false, err
	}
	if len(methods) > 0 {
		req := &structs.ACLAuthMethodBatchDeleteRequest{AuthMethodNames: []string{methods[0].Name}, EnterpriseMeta: *entMeta}
		return true, s.raftApplyDelete(structs.ACLAuthMethodDeleteRequestType, req)
	}
	return s.deleteNamespaceRolesAndPolicies(st, entMeta)
}

// deleteNamespaceRolesAndPolicies deletes one batch of the roles, and then
// of the policies, of the namespace of entMeta.
func (s *Server) deleteNamespaceRolesAndPolicies(st *state.Store, entMeta *acl.EnterpriseMeta) (done bool, err error) {
	_, roles, err := st.ACLRoleList(nil, "", entMeta)
	if err != nil {
		return false, err
	}
	if len(roles) > 0 {
		ids := make([]string, 0, min(len(roles), namespaceDeleteBatchSize))
		for _, r := range roles[:min(len(roles), namespaceDeleteBatchSize)] {
			ids = append(ids, r.ID)
		}
		return true, s.raftApplyDelete(structs.ACLRoleDeleteRequestType, &structs.ACLRoleBatchDeleteRequest{RoleIDs: ids})
	}
	_, policies, err := st.ACLPolicyList(nil, entMeta)
	if err != nil {
		return false, err
	}
	if len(policies) > 0 {
		ids := make([]string, 0, min(len(policies), namespaceDeleteBatchSize))
		for _, p := range policies[:min(len(policies), namespaceDeleteBatchSize)] {
			ids = append(ids, p.ID)
		}
		return true, s.raftApplyDelete(structs.ACLPolicyDeleteRequestType, &structs.ACLPolicyBatchDeleteRequest{PolicyIDs: ids})
	}
	return false, nil
}

// tokenIDs gives the accessor IDs of at most namespaceDeleteBatchSize
// tokens.
func tokenIDs(tokens structs.ACLTokens) []string {
	ids := make([]string, 0, min(len(tokens), namespaceDeleteBatchSize))
	for _, t := range tokens[:min(len(tokens), namespaceDeleteBatchSize)] {
		ids = append(ids, t.AccessorID)
	}
	return ids
}

// bindingRuleIDs gives the IDs of at most namespaceDeleteBatchSize binding
// rules.
func bindingRuleIDs(rules structs.ACLBindingRules) []string {
	ids := make([]string, 0, min(len(rules), namespaceDeleteBatchSize))
	for _, r := range rules[:min(len(rules), namespaceDeleteBatchSize)] {
		ids = append(ids, r.ID)
	}
	return ids
}

// raftApplyDelete applies a delete request and gives the error of the
// FSM, if any.
func (s *Server) raftApplyDelete(t structs.MessageType, req interface{}) error {
	resp, err := s.raftApply(t, req)
	if err != nil {
		return err
	}
	if respErr, ok := resp.(error); ok {
		return respErr
	}
	return nil
}
