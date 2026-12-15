// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

// Intentions gives all the intentions, from the service-intentions config
// entries.
func (s *Store) Intentions(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, structs.Intentions, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return configIntentionsListTxn(tx, ws, entMeta)
}

// IntentionMutation applies one intention change to the service-intentions
// config entries.
func (s *Store) IntentionMutation(idx uint64, op structs.IntentionOp, mut *structs.IntentionMutation) error {
	assert.That(mut != nil, "the intention mutation must not be nil")
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := intentionMutationTxn(tx, idx, op, mut); err != nil {
		return err
	}
	return tx.Commit()
}

// intentionMutationTxn applies one intention change in tx.
func intentionMutationTxn(tx WriteTxn, idx uint64, op structs.IntentionOp, mut *structs.IntentionMutation) error {
	switch op {
	case structs.IntentionOpCreate:
		return intentionMutationLegacyCreate(tx, idx, mut.Destination, mut.Value)
	case structs.IntentionOpUpdate:
		return intentionMutationLegacyUpdate(tx, idx, mut.ID, mut.Value)
	case structs.IntentionOpDelete:
		if mut.ID == "" {
			return intentionMutationDelete(tx, idx, mut.Destination, mut.Source)
		}
		return intentionMutationLegacyDelete(tx, idx, mut.ID)
	case structs.IntentionOpUpsert:
		return intentionMutationUpsert(tx, idx, mut.Destination, mut.Source, mut.Value)
	default:
		return fmt.Errorf("invalid intention mutation operation %q", op)
	}
}

// serviceIntentionsEntryTxn gives the service-intentions config entry of
// dest. It gives nil when there is no entry.
func serviceIntentionsEntryTxn(tx ReadTxn, dest structs.ServiceName) (*structs.ServiceIntentionsConfigEntry, error) {
	_, raw, err := configEntryTxn(tx, nil, structs.ServiceIntentions, dest.Name, &dest.EnterpriseMeta)
	if err != nil {
		return nil, fmt.Errorf("service-intentions config entry lookup failed: %w", err)
	}
	if raw == nil {
		return nil, nil
	}
	return asType[*structs.ServiceIntentionsConfigEntry](raw), nil
}

// newIntentionsEntry makes a service-intentions config entry for dest with
// one source.
func newIntentionsEntry(dest structs.ServiceName, value *structs.SourceIntention) *structs.ServiceIntentionsConfigEntry {
	return &structs.ServiceIntentionsConfigEntry{
		Kind:           structs.ServiceIntentions,
		Name:           dest.Name,
		EnterpriseMeta: dest.EnterpriseMeta,
		Sources:        []*structs.SourceIntention{value},
	}
}

// writeIntentionsEntryTxn normalizes and validates entry, then writes it.
func writeIntentionsEntryTxn(tx WriteTxn, idx uint64, entry *structs.ServiceIntentionsConfigEntry) error {
	assert.That(entry != nil, "the entry to write must not be nil")
	if err := entry.Normalize(); err != nil {
		return err
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	return ensureConfigEntryTxn(tx, idx, false, entry)
}

// writeLegacyIntentionsEntryTxn is like writeIntentionsEntryTxn, but it uses
// the rules of the ID-based intention API.
func writeLegacyIntentionsEntryTxn(tx WriteTxn, idx uint64, entry *structs.ServiceIntentionsConfigEntry) error {
	assert.That(entry != nil, "the entry to write must not be nil")
	if err := entry.LegacyNormalize(); err != nil {
		return err
	}
	if err := entry.LegacyValidate(); err != nil {
		return err
	}
	return ensureConfigEntryTxn(tx, idx, false, entry)
}

// deleteIntentionsEntryTxn deletes the service-intentions config entry.
func deleteIntentionsEntryTxn(tx WriteTxn, idx uint64, entry *structs.ServiceIntentionsConfigEntry) error {
	return deleteConfigEntryTxn(tx, idx, structs.ServiceIntentions, entry.Name, &entry.EnterpriseMeta)
}

// intentionMutationLegacyCreate adds a source with a legacy ID to the entry
// of dest.
func intentionMutationLegacyCreate(
	tx WriteTxn,
	idx uint64,
	dest structs.ServiceName,
	value *structs.SourceIntention,
) error {
	prev, err := serviceIntentionsEntryTxn(tx, dest)
	if err != nil {
		return err
	}
	if prev == nil {
		return writeLegacyIntentionsEntryTxn(tx, idx, newIntentionsEntry(dest, value))
	}
	if checkErr := checkLegacyIntentionApplyAllowed(prev); checkErr != nil {
		return checkErr
	}

	entry := prev.Clone()
	entry.Sources = append(entry.Sources, value)
	return writeLegacyIntentionsEntryTxn(tx, idx, entry)
}

// legacyIntentionEntryTxn gives the config entry that holds the intention
// with legacyID. The verb names the operation in the error.
func legacyIntentionEntryTxn(tx ReadTxn, legacyID, verb string) (*structs.ServiceIntentionsConfigEntry, error) {
	_, prev, ixn, err := configIntentionGetTxn(tx, nil, legacyID)
	if err != nil {
		return nil, fmt.Errorf("intention lookup failed: %w", err)
	}
	if ixn == nil || prev == nil {
		return nil, fmt.Errorf("cannot %s non-existent intention: '%s'", verb, legacyID)
	}
	if checkErr := checkLegacyIntentionApplyAllowed(prev); checkErr != nil {
		return nil, checkErr
	}
	return prev, nil
}

// intentionMutationLegacyUpdate changes the source with legacyID.
func intentionMutationLegacyUpdate(
	tx WriteTxn,
	idx uint64,
	legacyID string,
	value *structs.SourceIntention,
) error {
	prev, err := legacyIntentionEntryTxn(tx, legacyID, "modify")
	if err != nil {
		return err
	}

	entry := prev.Clone()
	if !entry.UpdateSourceByLegacyID(legacyID, value) {
		return fmt.Errorf("cannot modify non-existent intention: '%s'", legacyID)
	}
	return writeLegacyIntentionsEntryTxn(tx, idx, entry)
}

// intentionMutationDelete deletes the source src from the entry of dest. It
// deletes the entry when it has no more sources.
func intentionMutationDelete(
	tx WriteTxn,
	idx uint64,
	dest structs.ServiceName,
	src structs.ServiceName,
) error {
	prev, err := serviceIntentionsEntryTxn(tx, dest)
	if err != nil || prev == nil {
		return err
	}

	entry := prev.Clone()
	if !entry.DeleteSourceByName(src) {
		return nil
	}
	if len(entry.Sources) == 0 {
		return deleteIntentionsEntryTxn(tx, idx, prev)
	}
	return writeIntentionsEntryTxn(tx, idx, entry)
}

// intentionMutationLegacyDelete deletes the source with legacyID. It deletes
// the entry when it has no more sources.
func intentionMutationLegacyDelete(tx WriteTxn, idx uint64, legacyID string) error {
	prev, err := legacyIntentionEntryTxn(tx, legacyID, "delete")
	if err != nil {
		return err
	}

	entry := prev.Clone()
	if !entry.DeleteSourceByLegacyID(legacyID) {
		return fmt.Errorf("cannot delete non-existent intention: '%s'", legacyID)
	}
	if len(entry.Sources) == 0 {
		return deleteIntentionsEntryTxn(tx, idx, prev)
	}
	return writeLegacyIntentionsEntryTxn(tx, idx, entry)
}

// intentionMutationUpsert adds or replaces the source src in the entry of
// dest. Only the config entry API uses it.
func intentionMutationUpsert(
	tx WriteTxn,
	idx uint64,
	dest structs.ServiceName,
	src structs.ServiceName,
	value *structs.SourceIntention,
) error {
	prev, err := serviceIntentionsEntryTxn(tx, dest)
	if err != nil {
		return err
	}
	if prev == nil {
		return writeIntentionsEntryTxn(tx, idx, newIntentionsEntry(dest, value))
	}

	entry := prev.Clone()
	entry.UpsertSourceByName(src, value)
	return writeIntentionsEntryTxn(tx, idx, entry)
}

// checkLegacyIntentionApplyAllowed gives an error when an operator changed
// the entry through the config entry API. After that change, the ID-based
// intention API cannot change the entry.
func checkLegacyIntentionApplyAllowed(prevEntry *structs.ServiceIntentionsConfigEntry) error {
	if prevEntry == nil || prevEntry.LegacyIDFieldsAreAllSet() {
		return nil
	}

	sn := prevEntry.DestinationServiceName()
	return fmt.Errorf("cannot use legacy intention API to edit intentions with a destination of %q after editing them via a service-intentions config entry", sn.String())
}

// IntentionGet gives the intention with the legacy ID, and its config
// entry.
func (s *Store) IntentionGet(ws memdb.WatchSet, id string) (uint64, *structs.ServiceIntentionsConfigEntry, *structs.Intention, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return configIntentionGetTxn(tx, ws, id)
}

// IntentionGetExact gives the intention with the full unique name, and its
// config entry.
func (s *Store) IntentionGetExact(ws memdb.WatchSet, args *structs.IntentionQueryExact) (uint64, *structs.ServiceIntentionsConfigEntry, *structs.Intention, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return s.configIntentionGetExactTxn(tx, ws, args)
}

// IntentionDecisionOpts holds the input of IntentionDecision.
type IntentionDecisionOpts struct {
	Target           string
	Namespace        string
	Partition        string
	Peer             string
	Intentions       structs.SimplifiedIntentions
	MatchType        structs.IntentionMatchType
	DefaultDecision  acl.EnforcementDecision
	AllowPermissions bool
}

// IntentionDecision tells if the intentions allow a connection to or from the
// target.
//
// AllowPermissions gives the decision when the intention that matches has L7
// permissions. Set it to false for a connection between a source and a
// destination. Set it to true for a request on that connection.
func (s *Store) IntentionDecision(opts *IntentionDecisionOpts) (structs.IntentionDecisionSummary, error) {
	assert.That(opts != nil, "the decision options must not be nil")

	// Find the first intention that matches the target.
	var ixnMatch *structs.Intention
	for _, ixn := range opts.Intentions {
		if _, ok := connect.AuthorizeIntentionTarget(opts.Target, opts.Namespace, opts.Partition, opts.Peer, ixn, opts.MatchType); ok {
			ixnMatch = ixn
			break
		}
	}

	resp := structs.IntentionDecisionSummary{
		DefaultAllow: opts.DefaultDecision == acl.Allow,
	}
	if ixnMatch == nil {
		// No intention matches, so use the default decision.
		resp.Allowed = resp.DefaultAllow
		return resp, nil
	}

	resp.Allowed = ixnMatch.Action == structs.IntentionActionAllow
	if len(ixnMatch.Permissions) > 0 {
		// The function does not examine requests, so it cannot know if a
		// request agrees with the L7 permissions. Use AllowPermissions.
		resp.Allowed = opts.AllowPermissions
		resp.HasPermissions = true
	}
	resp.ExternalSource = ixnMatch.Meta[structs.MetaExternalSource]

	// An intention with a wildcard namespace and a specific name is not
	// permitted (*/web -> */api), so the namespaces do not change the result.
	if ixnMatch.SourceName != structs.WildcardSpecifier && ixnMatch.DestinationName != structs.WildcardSpecifier {
		resp.HasExact = true
	}

	return resp, nil
}

// IntentionMatch gives the intentions that match the namespace and the name
// of a source or a destination. A wildcard matches each value.
//
// The result has one list for each entry of args, in the same order. Each
// list is in the order of intention precedence, so result[0][0] is the first
// rule for the first entry.
func (s *Store) IntentionMatch(ws memdb.WatchSet, args *structs.IntentionQueryMatch) (uint64, []structs.Intentions, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	maxIdx, ixnsList, err := s.configIntentionMatchTxn(tx, ws, args)
	if err != nil {
		return 0, nil, err
	}
	if args.WithSamenessGroups {
		return maxIdx, ixnsList, nil
	}

	// The intentions can name sameness groups. Give them in the simple
	// form.
	var out []structs.Intentions
	for i, ixns := range ixnsList {
		partition := args.Entries[i].GetEnterpriseMeta().PartitionOrDefault()
		idx, simplified, simpleErr := getSimplifiedIntentions(tx, ws, ixns)
		if simpleErr != nil {
			return 0, nil, simpleErr
		}
		maxIdx = max(maxIdx, idx)
		out = append(out, filterIntentionsMatching(simplified, args.Type, partition))
	}

	return maxIdx, out, nil
}

// filterIntentionsMatching keeps the intentions with a source in partition
// when the match type is source. For other match types, it keeps all.
func filterIntentionsMatching(ixns structs.Intentions, matchType structs.IntentionMatchType, partition string) structs.Intentions {
	if matchType != structs.IntentionMatchSource {
		return ixns
	}

	var filtered structs.Intentions
	for _, ixn := range ixns {
		if partition == ixn.SourcePartitionOrDefault() {
			filtered = append(filtered, ixn)
		}
	}
	return filtered
}

// IntentionMatchOne gives the intentions that match the namespace and the
// name of one source or destination. A wildcard matches each value.
//
// The result is in the order of intention precedence, so result[0] is the
// first rule to match.
func (s *Store) IntentionMatchOne(
	ws memdb.WatchSet,
	entry structs.IntentionMatchEntry,
	matchType structs.IntentionMatchType,
	destinationType structs.IntentionTargetType,
) (uint64, structs.SimplifiedIntentions, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	return intentionMatchOneTxn(tx, ws, entry, matchType, destinationType)
}

// intentionMatchOneTxn is IntentionMatchOne in tx.
func intentionMatchOneTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	entry structs.IntentionMatchEntry,
	matchType structs.IntentionMatchType,
	destinationType structs.IntentionTargetType,
) (uint64, structs.SimplifiedIntentions, error) {
	maxIdx, ixns, err := configIntentionMatchOneTxn(tx, ws, entry, matchType, destinationType)
	if err != nil {
		return 0, nil, err
	}

	idx, simplified, err := getSimplifiedIntentions(tx, ws, ixns)
	if err != nil {
		return 0, nil, err
	}
	maxIdx = max(maxIdx, idx)

	partition := entry.GetEnterpriseMeta().PartitionOrDefault()
	return maxIdx, structs.SimplifiedIntentions(filterIntentionsMatching(simplified, matchType, partition)), nil
}

// ServiceWithDecision is a service and the intention decision for it.
type ServiceWithDecision struct {
	Name     structs.ServiceName
	Decision structs.IntentionDecisionSummary
}

// IntentionTopology gives the upstreams or the downstreams of a service. The
// intentions give them: when the intentions allow a connection from the
// target to a candidate service, the candidate is an upstream of the target.
func (s *Store) IntentionTopology(
	ws memdb.WatchSet,
	target structs.ServiceName,
	downstreams bool,
	defaultDecision acl.EnforcementDecision,
	intentionTarget structs.IntentionTargetType,
) (uint64, structs.ServiceList, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	query := topologyQuery{
		target:          target,
		downstreams:     downstreams,
		defaultDecision: defaultDecision,
		intentionTarget: intentionTarget,
	}
	idx, services, err := s.intentionTopologyTxn(tx, ws, &query)
	if err != nil {
		requested := "upstreams"
		if downstreams {
			requested = "downstreams"
		}
		return 0, nil, fmt.Errorf("failed to fetch %s for %s: %w", requested, target.String(), err)
	}

	resp := make(structs.ServiceList, 0, len(services))
	for _, svc := range services {
		resp = append(resp, structs.ServiceName{Name: svc.Name.Name, EnterpriseMeta: svc.Name.EnterpriseMeta})
	}
	return idx, resp, nil
}

// topologyQuery holds the input of intentionTopologyTxn.
type topologyQuery struct {
	target          structs.ServiceName
	downstreams     bool
	defaultDecision acl.EnforcementDecision
	intentionTarget structs.IntentionTargetType
}

// topologyMatchTypes gives the match type of the intention query and the
// match type of the decision. For upstreams, the target is the source of the
// intentions and each candidate is a destination. For downstreams, it is the
// opposite.
func topologyMatchTypes(downstreams bool) (query, decision structs.IntentionMatchType) {
	if downstreams {
		return structs.IntentionMatchDestination, structs.IntentionMatchSource
	}
	return structs.IntentionMatchSource, structs.IntentionMatchDestination
}

// intentionTopologyTxn gives the candidate services that the intentions
// allow, with the decision for each.
func (s *Store) intentionTopologyTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	query *topologyQuery,
) (uint64, []ServiceWithDecision, error) {
	assert.That(query != nil, "the topology query must not be nil")
	queryType, decisionType := topologyMatchTypes(query.downstreams)
	entry := structs.IntentionMatchEntry{
		Namespace: query.target.NamespaceOrDefault(),
		Partition: query.target.PartitionOrDefault(),
		Name:      query.target.Name,
	}
	maxIdx, intentions, err := intentionMatchOneTxn(tx, ws, entry, queryType, query.intentionTarget)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to query intentions for %s: %w", query.target.String(), err)
	}

	idx, candidates, err := topologyCandidatesTxn(tx, ws, query.downstreams, query.intentionTarget)
	if err != nil {
		return 0, nil, err
	}
	maxIdx = max(maxIdx, idx)

	idx, err = removeUnexportedTxn(tx, ws, query, candidates)
	if err != nil {
		return 0, nil, err
	}
	maxIdx = max(maxIdx, idx)

	opts := IntentionDecisionOpts{
		Intentions:       intentions,
		MatchType:        decisionType,
		DefaultDecision:  query.defaultDecision,
		AllowPermissions: true,
	}
	result, err := s.topologyDecisions(query, candidates, &opts)
	if err != nil {
		return 0, nil, err
	}
	return maxIdx, result, nil
}

// topologyDecisions gives the candidates that the intentions allow. The
// function sets the target fields of opts for each candidate.
func (s *Store) topologyDecisions(
	query *topologyQuery,
	candidates map[structs.ServiceName]struct{},
	opts *IntentionDecisionOpts,
) ([]ServiceWithDecision, error) {
	result := make([]ServiceWithDecision, 0, len(candidates))
	for candidate := range candidates {
		if candidate.Name == structs.ConsulServiceName || query.target.Matches(candidate) {
			continue
		}

		opts.Target = candidate.Name
		opts.Namespace = candidate.NamespaceOrDefault()
		opts.Partition = candidate.PartitionOrDefault()
		decision, err := s.IntentionDecision(opts)
		if err != nil {
			src, dst := query.target, candidate
			if query.downstreams {
				src, dst = candidate, query.target
			}
			return nil, fmt.Errorf("failed to get intention decision from (%s) to (%s): %w",
				src.String(), dst.String(), err)
		}
		if !decision.Allowed {
			continue
		}

		result = append(result, ServiceWithDecision{
			Name:     structs.ServiceName{Name: candidate.Name, EnterpriseMeta: candidate.EnterpriseMeta},
			Decision: decision,
		})
	}
	return result, nil
}

// removeUnexportedTxn removes from candidates each service of a partition
// that cannot connect to the target, or that the target cannot connect to.
// A service can connect to an upstream in its own partition. It can connect
// to an upstream in another partition only when that partition exports the
// upstream to it (ADR-0025).
//
// The function adds the exports that it reads to ws.
func removeUnexportedTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	query *topologyQuery,
	candidates map[structs.ServiceName]struct{},
) (uint64, error) {
	var maxIdx uint64
	home := query.target.PartitionOrDefault()
	exports := make(map[string][]structs.ExportedService)
	for candidate := range candidates {
		partition := candidate.PartitionOrDefault()
		if acl.EqualPartitions(partition, home) {
			continue
		}

		upstream, consumer := candidate, home
		if query.downstreams {
			upstream, consumer = query.target, partition
		}
		provider := upstream.PartitionOrDefault()
		services, ok := exports[provider]
		if !ok {
			idx, found, err := partitionExportsTxn(tx, ws, provider)
			if err != nil {
				return 0, fmt.Errorf("failed to read the exports of partition %q: %w", provider, err)
			}
			services, exports[provider] = found, found
			maxIdx = max(maxIdx, idx)
		}
		if !exportedToPartition(services, upstream.Name, upstream.NamespaceOrDefault(), consumer) {
			delete(candidates, candidate)
		}
	}
	return maxIdx, nil
}

// topologyCandidatesTxn gives the services that can be upstreams or
// downstreams, in all partitions. See removeUnexportedTxn.
//
// TODO(tproxy): the result includes services without a proxy. They cannot
// be upstreams or downstreams. Think about a limit to the services that
// proxies represent.
func topologyCandidatesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	downstreams bool,
	intentionTarget structs.IntentionTargetType,
) (idx uint64, services map[structs.ServiceName]struct{}, err error) {
	services = make(map[structs.ServiceName]struct{})

	// A destination can only be an upstream, because it can only be the
	// destination of an intention.
	kind := structs.ServiceKindDestination
	if intentionTarget == structs.IntentionTargetService {
		kind = structs.ServiceKindTypical
	}
	maxIdx, err := addServiceNamesOfKindTxn(tx, ws, kind, services)
	if err != nil {
		return 0, nil, err
	}

	switch {
	case downstreams:
		// An ingress gateway can only be a downstream, because mesh services
		// do not connect to it.
		idx, err = addServiceNamesOfKindTxn(tx, ws, structs.ServiceKindIngressGateway, services)
	case intentionTarget == structs.IntentionTargetService:
		idx, err = addVirtualIPServicesTxn(tx, ws, services)
	default:
	}
	if err != nil {
		return 0, nil, err
	}
	return max(maxIdx, idx), services, nil
}

// addServiceNamesOfKindTxn adds the names of the services of kind to
// services, in all namespaces.
func addServiceNamesOfKindTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	kind structs.ServiceKind,
	services map[structs.ServiceName]struct{},
) (uint64, error) {
	wildcardMeta := structs.WildcardEnterpriseMetaInPartition(structs.WildcardSpecifier)
	idx, names, err := serviceNamesOfKindTxn(tx, ws, kind, *wildcardMeta)
	if err != nil {
		return 0, fmt.Errorf("failed to list service names of kind %q: %w", kind, err)
	}
	for _, name := range names {
		services[name.Service] = struct{}{}
	}
	return idx, nil
}

// addVirtualIPServicesTxn adds the services that have a virtual IP. A
// virtual service can have no instance yet, but a transparent proxy must
// find its discovery chain for failover. A virtual service is not a
// downstream, because it uses the identity of the service that calls it.
func addVirtualIPServicesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	services map[structs.ServiceName]struct{},
) (uint64, error) {
	idx, vips, err := servicesVirtualIPsTxn(tx, ws)
	if err != nil {
		return 0, fmt.Errorf("failed to list service virtual IPs: %w", err)
	}
	for i := range vips {
		services[vips[i].Service.ServiceName] = struct{}{}
	}
	return idx, nil
}
