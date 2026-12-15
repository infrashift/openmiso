// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"sort"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/structs"
)

// ServiceIntentionLegacyIDIndex is the index of the legacy IDs of the
// sources of a service-intentions config entry.
type ServiceIntentionLegacyIDIndex struct {
	uuidFieldIndex memdb.UUIDFieldIndex // The index uses its UUID parser.
}

// FromObject gives a key for each source with a legacy ID.
func (s *ServiceIntentionLegacyIDIndex) FromObject(obj interface{}) (ok bool, keys [][]byte, err error) {
	entry, ok := obj.(structs.ConfigEntry)
	if !ok {
		return false, nil, fmt.Errorf("object is not a ConfigEntry")
	}

	if entry.GetKind() != structs.ServiceIntentions {
		return false, nil, nil
	}

	ixnEntry, ok := entry.(*structs.ServiceIntentionsConfigEntry)
	if !ok {
		return false, nil, nil
	}

	// Only legacy data has legacy IDs, so the slice has no initial size.
	var vals [][]byte
	for _, src := range ixnEntry.Sources {
		if src.LegacyID != "" {
			arg, err := s.FromArgs(src.LegacyID)
			if err != nil {
				return false, nil, err
			}
			vals = append(vals, arg)
		}
	}

	if len(vals) == 0 {
		return false, nil, nil
	}

	return true, vals, nil
}

// FromArgs gives the key of one UUID argument.
func (s *ServiceIntentionLegacyIDIndex) FromArgs(args ...interface{}) ([]byte, error) {
	arg, err := s.uuidFieldIndex.FromArgs(args...)
	if err != nil {
		return nil, err
	}

	// Add a null terminator.
	b := make([]byte, 0, len(arg)+1)
	b = append(b, arg...)
	b = append(b, '\x00')
	return b, nil
}

// PrefixFromArgs gives the key of FromArgs without the null terminator.
func (s *ServiceIntentionLegacyIDIndex) PrefixFromArgs(args ...interface{}) ([]byte, error) {
	val, err := s.FromArgs(args...)
	if err != nil {
		return nil, err
	}

	// Remove the null terminator. The rest is the prefix.
	n := len(val)
	if n > 0 {
		return val[:n-1], nil
	}
	return val, nil
}

// SamenessGroupMemberIndex is the index of the member partitions of a
// sameness group.
type SamenessGroupMemberIndex struct{}

// FromObject gives a key for each member partition of a sameness group.
func (s *SamenessGroupMemberIndex) FromObject(obj interface{}) (ok bool, keys [][]byte, err error) {
	entry, ok := obj.(structs.ConfigEntry)
	if !ok {
		return false, nil, fmt.Errorf("object is not a ConfigEntry")
	}

	sg, ok := entry.(*structs.SamenessGroupConfigEntry)
	if !ok {
		return false, nil, nil
	}

	vals := make([][]byte, 0)
	for _, m := range sg.AllMembers() {
		if m.Partition == "" {
			continue
		}

		// Add 1 for the null terminator.
		buf := newIndexBuilder(len(m.Partition) + 1)
		buf.String(m.Partition)
		vals = append(vals, buf.Bytes())
	}

	if len(vals) == 0 {
		return false, nil, nil
	}

	return true, vals, nil
}

// FromArgs gives the key of one partition argument.
func (s *SamenessGroupMemberIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	arg, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("argument must be a string: %#v", args[0])
	}
	buf := newIndexBuilder(len(arg) + 1)
	buf.String(arg)
	return buf.Bytes(), nil
}

// ServiceIntentionSourceSamenessGroupIndex is the index of the sources of a
// service-intentions config entry that name a sameness group.
type ServiceIntentionSourceSamenessGroupIndex struct{}

// FromObject gives a key for each source with a sameness group.
func (s *ServiceIntentionSourceSamenessGroupIndex) FromObject(obj interface{}) (ok bool, keys [][]byte, err error) {
	entry, ok := obj.(structs.ConfigEntry)
	if !ok {
		return false, nil, fmt.Errorf("object is not a ConfigEntry")
	}

	ixnEntry, ok := entry.(*structs.ServiceIntentionsConfigEntry)
	if !ok {
		return false, nil, nil
	}

	vals := make([][]byte, 0, len(ixnEntry.Sources))
	for _, src := range ixnEntry.Sources {
		sg := src.SamenessGroup
		if sg == "" {
			continue
		}

		sn := structs.ServiceName{
			Name:           src.Name,
			EnterpriseMeta: acl.NewEnterpriseMetaWithPartition(ixnEntry.PartitionOrDefault(), src.NamespaceOrDefault()),
		}.String()

		// Add 2 for the null terminator after each string.
		buf := newIndexBuilder(len(sg) + len(sn) + 2)
		buf.String(sg)
		buf.String(sn)
		vals = append(vals, buf.Bytes())
	}

	if len(vals) == 0 {
		return false, nil, nil
	}

	return true, vals, nil
}

// FromArgs gives the key of one structs.ServiceNameWithSamenessGroup.
func (s *ServiceIntentionSourceSamenessGroupIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	arg, ok := args[0].(structs.ServiceNameWithSamenessGroup)
	if !ok {
		return nil, fmt.Errorf("argument must be a structs.ServiceID: %#v", args[0])
	}
	// An intention query cannot use a peered service as a source.
	sg := arg.SamenessGroup
	sn := arg.String()
	// Add 2 for the null terminator after each string.
	buf := newIndexBuilder(len(sg) + len(sn) + 2)
	buf.String(sg)
	buf.String(sn)
	return buf.Bytes(), nil
}

// ServiceIntentionSourceIndex is the index of the sources of a
// service-intentions config entry without a sameness group.
type ServiceIntentionSourceIndex struct{}

// FromObject gives a key for each source without a sameness group.
func (s *ServiceIntentionSourceIndex) FromObject(obj interface{}) (ok bool, keys [][]byte, err error) {
	entry, ok := obj.(structs.ConfigEntry)
	if !ok {
		return false, nil, fmt.Errorf("object is not a ConfigEntry")
	}

	if entry.GetKind() != structs.ServiceIntentions {
		return false, nil, nil
	}

	ixnEntry, ok := entry.(*structs.ServiceIntentionsConfigEntry)
	if !ok {
		return false, nil, nil
	}

	vals := make([][]byte, 0, len(ixnEntry.Sources))
	for _, src := range ixnEntry.Sources {
		if src.SamenessGroup != "" {
			continue
		}

		peer := src.Peer
		if peer == "" {
			peer = structs.LocalPeerKeyword
		}
		sn := src.SourceServiceName()
		vals = append(vals, intentionSourceKey(peer, &sn))
	}

	if len(vals) == 0 {
		return false, nil, nil
	}

	return true, vals, nil
}

// FromArgs gives the key of one structs.ServiceName argument.
func (s *ServiceIntentionSourceIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("must provide only a single argument")
	}
	arg, ok := args[0].(structs.ServiceName)
	if !ok {
		return nil, fmt.Errorf("argument must be a structs.ServiceID: %#v", args[0])
	}
	// An intention query cannot use a peered service as a source.
	return intentionSourceKey(structs.LocalPeerKeyword, &arg), nil
}

// intentionSourceKey gives the peer, the name and the namespace of the
// source of an intention, each with a null terminator (ADR-0024).
func intentionSourceKey(peer string, sn *structs.ServiceName) []byte {
	var b indexBuilder
	b.String(peer)
	b.String(sn.Name)
	addTenancy(&b, sn.PartitionOrDefault(), sn.NamespaceOrDefault())
	return b.Bytes()
}

// configIntentionsListTxn gives the intentions of all the service-intentions
// config entries, in the order of precedence.
func configIntentionsListTxn(tx ReadTxn, ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (
	idx uint64, results structs.Intentions, err error,
) {
	idx = maxIndexTxn(tx, tableConfigEntries)

	iter, err := getAllConfigEntriesByKindWithTxn(tx, structs.ServiceIntentions)
	if err != nil {
		return 0, nil, fmt.Errorf("failed config entry lookup: %w", err)
	}

	ws.Add(iter.WatchCh())

	results = configIntentionsConvertToList(iter, entMeta)

	sort.Sort(structs.IntentionPrecedenceSorter(results))

	return idx, results, nil
}

// configIntentionGetTxn gives the intention with the legacy ID, and its
// config entry.
func configIntentionGetTxn(tx ReadTxn, ws memdb.WatchSet, id string) (
	idx uint64, entry *structs.ServiceIntentionsConfigEntry, ixn *structs.Intention, err error,
) {
	idx = maxIndexTxn(tx, tableConfigEntries)
	if idx < 1 {
		idx = 1
	}

	watchCh, current, err := tx.FirstWatch(tableConfigEntries, indexIntentionLegacyID, id)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("failed config entry lookup: %w", err)
	}
	ws.Add(watchCh)
	if current == nil {
		return idx, nil, nil, nil
	}

	conf, ok := current.(*structs.ServiceIntentionsConfigEntry)
	if !ok {
		return 0, nil, nil, fmt.Errorf("config entry is an invalid type: %T", current)
	}

	for _, src := range conf.Sources {
		if src.LegacyID == id {
			ixn = conf.ToIntention(src)
			return idx, conf, ixn, nil
		}
	}

	// The index found the entry, so a source has the ID. The code does not
	// expect to get here.
	return idx, nil, nil, nil
}

// configIntentionGetExactTxn gives the intention from the source to the
// destination of args, and its config entry.
func (s *Store) configIntentionGetExactTxn(tx ReadTxn, ws memdb.WatchSet, args *structs.IntentionQueryExact) (uint64, *structs.ServiceIntentionsConfigEntry, *structs.Intention, error) {
	if err := args.Validate(); err != nil {
		return 0, nil, nil, err
	}

	idx, entry, err := getServiceIntentionsConfigEntryTxn(tx, ws, args.DestinationName, nil, args.DestinationEnterpriseMeta())
	if err != nil {
		return 0, nil, nil, err
	} else if entry == nil {
		return idx, nil, nil, nil
	}

	psn := structs.PeeredServiceName{
		Peer:        args.SourcePeer,
		ServiceName: structs.NewServiceName(args.SourceName, args.SourceEnterpriseMeta()),
	}

	for _, src := range entry.Sources {
		if psn.Peer == src.Peer && psn.ServiceName == src.SourceServiceName() {
			ixn := entry.ToIntention(src)
			return idx, entry, ixn, nil
		}
	}

	return idx, nil, nil, nil
}

// configIntentionMatchTxn gives the intentions that match each entry of args.
func (s *Store) configIntentionMatchTxn(tx ReadTxn, ws memdb.WatchSet, args *structs.IntentionQueryMatch) (uint64, []structs.Intentions, error) {
	maxIndex := uint64(1)

	// The queries repeat some names, for example */*. A cache can make
	// this faster in the future, without a change to the tests.
	results := make([]structs.Intentions, len(args.Entries))
	for i, entry := range args.Entries {
		index, ixns, err := configIntentionMatchOneTxn(tx, ws, entry, args.Type, structs.IntentionTargetService)
		if err != nil {
			return 0, nil, err
		}
		if index > maxIndex {
			maxIndex = index
		}

		results[i] = ixns
	}

	return maxIndex, results, nil
}

// configIntentionMatchOneTxn gives the intentions that match one entry.
func configIntentionMatchOneTxn(
	tx ReadTxn, ws memdb.WatchSet,
	matchEntry structs.IntentionMatchEntry,
	matchType structs.IntentionMatchType,
	targetType structs.IntentionTargetType,
) (uint64, structs.Intentions, error) {
	switch matchType {
	// Only a source match uses targetType. An egress destination can only
	// be the destination of an intention in the mesh.
	case structs.IntentionMatchSource:
		return readSourceIntentionsFromConfigEntriesTxn(tx, ws, matchEntry.Name, matchEntry.GetEnterpriseMeta(), targetType)
	case structs.IntentionMatchDestination:
		return readDestinationIntentionsFromConfigEntriesTxn(tx, ws, matchEntry.Name, matchEntry.GetEnterpriseMeta())
	default:
		return 0, nil, fmt.Errorf("invalid intention match type: %s", matchType)
	}
}

// readSourceIntentionsFromConfigEntriesTxn gives the intentions with the
// service as a source, in the order of precedence.
func readSourceIntentionsFromConfigEntriesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
	targetType structs.IntentionTargetType,
) (uint64, structs.Intentions, error) {
	idx := maxIndexTxn(tx, tableConfigEntries)

	var (
		results structs.Intentions
		err     error
	)

	names := getIntentionPrecedenceMatchServiceNames(serviceName, entMeta)
	// A source "*/*" matches each service in each namespace of the
	// partition. Only the source side has this form: a destination
	// namespace cannot be the wildcard (ADR-0024, ADR-0025).
	if entMeta.NamespaceOrDefault() != structs.WildcardSpecifier {
		names = append(names, structs.NewServiceName(structs.WildcardSpecifier, structs.WildcardEnterpriseMetaInPartition(entMeta.PartitionOrDefault())))
	}
	for _, sn := range names {
		results, err = readSourceIntentionsFromConfigEntriesForServiceTxn(tx, ws, sn.Name, &sn.EnterpriseMeta, results, targetType)
		if err != nil {
			return 0, nil, err
		}

		results, err = readSourceSamenessIntentionsFromConfigEntriesForServiceTxn(tx, ws, sn.Name, &sn.EnterpriseMeta, results, targetType)
		if err != nil {
			return 0, nil, err
		}
	}

	sort.Sort(structs.IntentionPrecedenceSorter(results))

	return idx, results, nil
}

// readSourceIntentionsFromConfigEntriesForServiceTxn adds to results the
// intentions with the service as a source that match targetType.
func readSourceIntentionsFromConfigEntriesForServiceTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	sourceEntMeta *acl.EnterpriseMeta,
	results structs.Intentions,
	targetType structs.IntentionTargetType,
) (structs.Intentions, error) {
	sn := structs.NewServiceName(serviceName, sourceEntMeta)
	iter, err := tx.Get(tableConfigEntries, indexSource, sn)
	if err != nil {
		return nil, fmt.Errorf("failed config entry lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	for v := iter.Next(); v != nil; v = iter.Next() {
		entry := asType[*structs.ServiceIntentionsConfigEntry](v)
		results, err = appendSourceIntentions(tx, results, entry, sn, targetType)
		if err != nil {
			return nil, err
		}
	}

	return results, nil
}

// appendSourceIntentions adds to results the intentions of the entry with
// the source sn that match targetType.
func appendSourceIntentions(
	tx ReadTxn,
	results structs.Intentions,
	entry *structs.ServiceIntentionsConfigEntry,
	sn structs.ServiceName,
	targetType structs.IntentionTargetType,
) (structs.Intentions, error) {
	dest := entry.DestinationServiceName()
	kind, err := serviceIntentionsToGatewayServiceKind(tx, dest.Name, dest.EnterpriseMeta)
	if err != nil {
		return nil, err
	}

	for _, src := range entry.Sources {
		if src.SourceServiceName() != sn {
			continue
		}
		canAdd, err := intentionMatches(targetType, kind, entry.HasWildcardDestination())
		if err != nil {
			return nil, err
		}
		if canAdd {
			results = append(results, entry.ToIntention(src))
		}
	}
	return results, nil
}

// serviceIntentionsToGatewayServiceKind gives the gateway service kind of
// the destination of an intention.
func serviceIntentionsToGatewayServiceKind(tx ReadTxn, serviceName string, entMeta acl.EnterpriseMeta) (structs.GatewayServiceKind, error) {
	var err error
	kind := structs.GatewayServiceKindService

	// A wildcard namespace or partition means a service intention. A query
	// for a destination intention never uses a wildcard.
	if entMeta.NamespaceOrDefault() != acl.WildcardName && entMeta.PartitionOrDefault() != acl.WildcardName {
		kind, err = GatewayServiceKind(tx, serviceName, &entMeta)
		if err != nil {
			return kind, err
		}
	}

	return kind, nil
}

// intentionMatches reports whether an intention with the gateway service
// kind matches targetType.
func intentionMatches(targetType structs.IntentionTargetType, kind structs.GatewayServiceKind, wildcardDestination bool) (bool, error) {
	var canAdd bool
	switch targetType {
	case structs.IntentionTargetService:
		canAdd = kind == structs.GatewayServiceKindService || kind == structs.GatewayServiceKindUnknown
	case structs.IntentionTargetDestination:
		// A wildcard intention also applies to the destinations.
		canAdd = kind == structs.GatewayServiceKindDestination || wildcardDestination
	default:
		return false, fmt.Errorf("invalid target type")
	}

	return canAdd, nil
}

// readDestinationIntentionsFromConfigEntriesTxn gives the intentions with
// the service as a destination, in the order of precedence.
func readDestinationIntentionsFromConfigEntriesTxn(tx ReadTxn, ws memdb.WatchSet, serviceName string, entMeta *acl.EnterpriseMeta) (uint64, structs.Intentions, error) {
	idx := maxIndexTxn(tx, tableConfigEntries)

	var results structs.Intentions

	names := getIntentionPrecedenceMatchServiceNames(serviceName, entMeta)
	for _, sn := range names {
		_, entry, err := getServiceIntentionsConfigEntryTxn(tx, ws, sn.Name, nil, &sn.EnterpriseMeta)
		if err != nil {
			return 0, nil, err
		} else if entry != nil {
			results = append(results, entry.ToIntentions()...)
		}
	}
	sort.Sort(structs.IntentionPrecedenceSorter(results))

	return idx, results, nil
}
