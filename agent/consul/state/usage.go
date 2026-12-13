// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const (
	serviceNamesUsageTable      = "service-names"
	kvUsageTable                = "kv-entries"
	connectNativeInstancesTable = "connect-native"
	connectPrefix               = "connect-mesh"

	tableUsage = "usage"
)

// allConnectKinds gives the service kinds of the Connect usage data.
func allConnectKinds() []string {
	return []string{
		string(structs.ServiceKindConnectProxy),
		string(structs.ServiceKindIngressGateway),
		string(structs.ServiceKindMeshGateway),
		string(structs.ServiceKindTerminatingGateway),
		string(structs.ServiceKindAPIGateway),
		connectNativeInstancesTable,
	}
}

// usageTableSchema gives the table schema of the usage data.
func usageTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableUsage,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field:     "ID",
					Lowercase: true,
				},
			},
		},
	}
}

// UsageEntry is the count of an identifier in the state store, with the
// last index of a change.
type UsageEntry struct {
	ID    string
	Index uint64
	Count int
}

// NodeUsage is the usage data of the nodes.
type NodeUsage struct {
	Nodes int
	EnterpriseNodeUsage
}

// PeeringUsage is the usage data of the peerings.
type PeeringUsage struct {
	// Peerings is the number of peerings.
	Peerings int
	EnterprisePeeringUsage
}

// KVUsage is the usage data of the KV entries.
type KVUsage struct {
	KVCount int
	EnterpriseKVUsage
}

// ConfigEntryUsage is the usage data of the config entries, by kind.
type ConfigEntryUsage struct {
	ConfigByKind map[string]int
	EnterpriseConfigEntryUsage
}

// uniqueServiceState tells how a transaction changed a service name.
type uniqueServiceState int

// The changes of a service name.
const (
	// NoChange tells that the service name had instances before and after
	// the transaction.
	NoChange uniqueServiceState = 0
	// Deleted tells that the transaction deleted the last instance.
	Deleted uniqueServiceState = 1
	// Created tells that the transaction added the first instances.
	Created uniqueServiceState = 2
)

// updateUsage calculates the changes of the usage data for the memdb
// changes of a transaction, and writes them.
func updateUsage(tx WriteTxn, changes Changes) error {
	usageDeltas := make(map[string]int)
	serviceNameChanges := make(map[structs.ServiceName]int)
	for _, change := range changes.Changes {
		addChangeUsage(change, usageDeltas, serviceNameChanges)
	}

	serviceStates, err := updateServiceNameUsage(tx, usageDeltas, serviceNameChanges)
	if err != nil {
		return err
	}
	addEnterpriseServiceUsage(usageDeltas, serviceStates)

	idx := changes.Index
	// A restore from a snapshot has index 0. Use the highest index of the
	// tables with usage data.
	if idx == 0 {
		idx = maxIndexTxn(tx, tableNodes, tableServices, "kvs")
	}

	return writeUsageDeltas(tx, idx, usageDeltas)
}

// addChangeUsage adds the usage changes of one memdb change to usageDeltas
// and serviceNameChanges.
func addChangeUsage(change memdb.Change, usageDeltas map[string]int, serviceNameChanges map[structs.ServiceName]int) {
	delta := 0
	switch {
	case change.Created():
		delta = 1
	case change.Deleted():
		delta = -1
	}

	switch change.Table {
	case tableNodes:
		// The usage data does not count peered nodes, so that a node does
		// not count two times.
		if asType[*structs.Node](changeObject(change)).PeerName != "" {
			return
		}
		usageDeltas[change.Table] += delta
		addEnterpriseNodeUsage(usageDeltas, change)

	case tablePeering:
		usageDeltas[change.Table] += delta
		addEnterprisePeeringUsage(usageDeltas, change)

	case tableServices:
		addServiceChangeUsage(change, delta, usageDeltas, serviceNameChanges)

	case "kvs":
		usageDeltas[change.Table] += delta
		addEnterpriseKVUsage(usageDeltas, change)

	case tableConfigEntries:
		entry := asType[structs.ConfigEntry](changeObject(change))
		usageDeltas[configEntryUsageTableName(entry.GetKind())] += delta
		addEnterpriseConfigEntryUsage(usageDeltas, change)
	}
}

// addServiceChangeUsage adds the usage changes of one change of the
// services table.
func addServiceChangeUsage(change memdb.Change, delta int, usageDeltas map[string]int, serviceNameChanges map[structs.ServiceName]int) {
	svc := asType[*structs.ServiceNode](changeObject(change))
	// The usage data does not count peered services, so that a service
	// does not count two times.
	if svc.PeerName != "" {
		return
	}
	usageDeltas[change.Table] += delta
	addEnterpriseServiceInstanceUsage(usageDeltas, change)

	connectDeltas(change, usageDeltas, delta)
	billableServiceInstancesDeltas(change, usageDeltas, delta)

	// Record the change of each service name, to compare with the memdb
	// state at the end. An update can change the name of a service.
	if serviceNameChanged(change) {
		serviceNameChanges[svc.CompoundServiceName().ServiceName]++
		before := asType[*structs.ServiceNode](change.Before)
		serviceNameChanges[before.CompoundServiceName().ServiceName]--
		return
	}
	serviceNameChanges[svc.CompoundServiceName().ServiceName] += delta
}

// updateServiceNameUsage compares the change of the instances of each
// service name with the instances at the end of the transaction. So it
// finds the names that the transaction added or deleted, also when one
// transaction has many changes for one name.
func updateServiceNameUsage(
	tx WriteTxn, usageDeltas map[string]int, serviceNameChanges map[structs.ServiceName]int,
) (map[structs.ServiceName]uniqueServiceState, error) {
	serviceStates := make(map[structs.ServiceName]uniqueServiceState, len(serviceNameChanges))
	for svc, delta := range serviceNameChanges {
		q := Query{
			Value:          svc.Name,
			EnterpriseMeta: svc.EnterpriseMeta,
		}
		serviceIter, err := tx.Get(tableServices, indexService, q)
		if err != nil {
			return nil, err
		}

		count := 0
		for service := serviceIter.Next(); service != nil; service = serviceIter.Next() {
			count++
		}

		serviceState := NoChange
		switch count {
		case 0:
			// The name has no instances now, so the transaction deleted
			// the last instance.
			serviceState = Deleted
			usageDeltas[serviceNamesUsageTable]--
		case delta:
			// All the instances are new, so the transaction added the
			// service name.
			serviceState = Created
			usageDeltas[serviceNamesUsageTable]++
		}

		serviceStates[svc] = serviceState
	}

	return serviceStates, nil
}

// serviceNameChanged reports whether the change is an update that changed
// the service name.
func serviceNameChanged(change memdb.Change) bool {
	if !change.Updated() {
		return false
	}
	before := asType[*structs.ServiceNode](change.Before)
	after := asType[*structs.ServiceNode](change.After)
	return before.ServiceName != after.ServiceName
}

// connectUsageTableName gives the usage ID of the Connect instances of a
// kind.
func connectUsageTableName(kind string) string {
	return fmt.Sprintf("%s-%s", connectPrefix, kind)
}

// configEntryUsageTableName gives the usage ID of the config entries of a
// kind.
func configEntryUsageTableName(kind string) string {
	return fmt.Sprintf("%s-%s", tableConfigEntries, kind)
}

// connectDeltas adds the changes of the Connect instance counts for one
// change of the services table.
func connectDeltas(change memdb.Change, usageDeltas map[string]int, delta int) {
	if change.Updated() {
		connectUpdateDeltas(
			asType[*structs.ServiceNode](change.Before),
			asType[*structs.ServiceNode](change.After),
			usageDeltas,
		)
		return
	}
	svc := asType[*structs.ServiceNode](changeObject(change))
	if svc.ServiceKind != structs.ServiceKindTypical {
		usageDeltas[connectUsageTableName(string(svc.ServiceKind))] += delta
	}
	if svc.ServiceConnect.Native {
		usageDeltas[connectUsageTableName(connectNativeInstancesTable)] += delta
	}
	addEnterpriseConnectServiceInstanceUsage(usageDeltas, svc, delta)
}

// connectUpdateDeltas adds the changes of the Connect instance counts for
// an update. It removes the instance from the count of the old kind. It
// adds the instance to the count of the new kind. Typical kinds have no
// count. A change of the native setting also changes the native count.
func connectUpdateDeltas(before, after *structs.ServiceNode, usageDeltas map[string]int) {
	if before.ServiceKind != structs.ServiceKindTypical {
		usageDeltas[connectUsageTableName(string(before.ServiceKind))]--
		addEnterpriseConnectServiceInstanceUsage(usageDeltas, before, -1)
	}
	if after.ServiceKind != structs.ServiceKindTypical {
		usageDeltas[connectUsageTableName(string(after.ServiceKind))]++
		addEnterpriseConnectServiceInstanceUsage(usageDeltas, after, 1)
	}

	if before.ServiceConnect.Native == after.ServiceConnect.Native {
		return
	}
	if before.ServiceConnect.Native {
		usageDeltas[connectUsageTableName(connectNativeInstancesTable)]--
		addEnterpriseConnectServiceInstanceUsage(usageDeltas, before, -1)
		return
	}
	usageDeltas[connectUsageTableName(connectNativeInstancesTable)]++
	addEnterpriseConnectServiceInstanceUsage(usageDeltas, after, 1)
}

// billableServiceInstancesDeltas adds the changes of the billable instance
// count. A billable instance has the typical kind (not Connect, or Connect
// native). The instances of the "miso" service are not billable.
func billableServiceInstancesDeltas(change memdb.Change, usageDeltas map[string]int, delta int) {
	if change.Updated() {
		billableUpdateDeltas(
			asType[*structs.ServiceNode](change.Before),
			asType[*structs.ServiceNode](change.After),
			usageDeltas,
		)
		return
	}
	svc := asType[*structs.ServiceNode](changeObject(change))
	if svc.ServiceKind == structs.ServiceKindTypical && svc.ServiceName != structs.ConsulServiceName {
		usageDeltas[billableServiceInstancesTableName()] += delta
		addEnterpriseBillableServiceInstanceUsage(usageDeltas, svc, delta)
	}
}

// billableUpdateDeltas adds the changes of the billable instance count for
// an update. The delta of an update is 0, so the function adds or removes
// 1 for each case:
//  1. The name changed from "miso", and the kind is typical: add 1.
//  2. The name changed to "miso": remove 1. The "miso" service does not
//     usually change its name, but the count must stay correct.
//  3. The kind changed to typical: add 1. The kind changed from typical:
//     remove 1.
func billableUpdateDeltas(before, after *structs.ServiceNode, usageDeltas map[string]int) {
	table := billableServiceInstancesTableName()
	wasServer := before.ServiceName == structs.ConsulServiceName
	isServer := after.ServiceName == structs.ConsulServiceName
	if wasServer && !isServer && after.ServiceKind == structs.ServiceKindTypical {
		usageDeltas[table]++
		addEnterpriseBillableServiceInstanceUsage(usageDeltas, after, 1)
	}
	if !wasServer && isServer {
		usageDeltas[table]--
		addEnterpriseBillableServiceInstanceUsage(usageDeltas, before, -1)
	}

	wasTypical := before.ServiceKind == structs.ServiceKindTypical
	isTypical := after.ServiceKind == structs.ServiceKindTypical
	switch {
	case !wasTypical && isTypical:
		usageDeltas[table]++
		addEnterpriseBillableServiceInstanceUsage(usageDeltas, after, 1)
	case wasTypical && !isTypical:
		usageDeltas[table]--
		addEnterpriseBillableServiceInstanceUsage(usageDeltas, before, -1)
	}
}

// writeUsageDeltas adds each delta to its usage entry and records idx on
// the entry. A count below zero becomes zero: the store does not refuse
// the change, but the count must not underflow.
func writeUsageDeltas(tx WriteTxn, idx uint64, usageDeltas map[string]int) error {
	for id, delta := range usageDeltas {
		raw, err := tx.First(tableUsage, indexID, id)
		if err != nil {
			return fmt.Errorf("failed to retrieve existing usage entry: %w", err)
		}

		count := delta
		if raw != nil {
			count += asType[*UsageEntry](raw).Count
		}
		err = tx.Insert(tableUsage, &UsageEntry{
			ID:    id,
			Count: max(count, 0),
			Index: idx,
		})
		if err != nil {
			return fmt.Errorf("failed to update usage entry: %w", err)
		}
	}
	return nil
}

// NodeUsage gives the last Raft index and the usage data of the nodes.
func (s *Store) NodeUsage() (uint64, NodeUsage, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	nodes, err := firstUsageEntry(nil, tx, tableNodes)
	if err != nil {
		return 0, NodeUsage{}, fmt.Errorf("failed nodes lookup: %w", err)
	}

	usage := NodeUsage{
		Nodes: nodes.Count,
	}
	results, err := compileEnterpriseNodeUsage(tx, usage)
	if err != nil {
		return 0, NodeUsage{}, fmt.Errorf("failed nodes lookup: %w", err)
	}

	return nodes.Index, results, nil
}

// PeeringUsage gives the last Raft index and the usage data of the
// peerings.
func (s *Store) PeeringUsage() (uint64, PeeringUsage, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	peerings, err := firstUsageEntry(nil, tx, tablePeering)
	if err != nil {
		return 0, PeeringUsage{}, fmt.Errorf("failed peerings lookup: %w", err)
	}

	usage := PeeringUsage{
		Peerings: peerings.Count,
	}
	results, err := compileEnterprisePeeringUsage(tx, usage)
	if err != nil {
		return 0, PeeringUsage{}, fmt.Errorf("failed peerings lookup: %w", err)
	}

	return peerings.Index, results, nil
}

// ServiceUsage gives the last Raft index and the usage data of the
// services.
func (s *Store) ServiceUsage(ws memdb.WatchSet) (uint64, structs.ServiceUsage, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	serviceInstances, err := firstUsageEntry(ws, tx, tableServices)
	if err != nil {
		return 0, structs.ServiceUsage{}, fmt.Errorf("failed services lookup: %w", err)
	}

	services, err := firstUsageEntry(ws, tx, serviceNamesUsageTable)
	if err != nil {
		return 0, structs.ServiceUsage{}, fmt.Errorf("failed services lookup: %w", err)
	}

	nodes, err := firstUsageEntry(ws, tx, tableNodes)
	if err != nil {
		return 0, structs.ServiceUsage{}, fmt.Errorf("failed nodes lookup: %w", err)
	}

	kinds := allConnectKinds()
	serviceKindInstances := make(map[string]int, len(kinds))
	for _, kind := range kinds {
		var usage *UsageEntry
		usage, err = firstUsageEntry(ws, tx, connectUsageTableName(kind))
		if err != nil {
			return 0, structs.ServiceUsage{}, fmt.Errorf("failed services lookup: %w", err)
		}
		serviceKindInstances[kind] = usage.Count
	}

	billableServiceInstances, err := firstUsageEntry(ws, tx, billableServiceInstancesTableName())
	if err != nil {
		return 0, structs.ServiceUsage{}, fmt.Errorf("failed billable services lookup: %w", err)
	}

	usage := structs.ServiceUsage{
		ServiceInstances:         serviceInstances.Count,
		Services:                 services.Count,
		ConnectServiceInstances:  serviceKindInstances,
		BillableServiceInstances: billableServiceInstances.Count,
		Nodes:                    nodes.Count,
	}
	results, err := compileEnterpriseServiceUsage(ws, tx, usage)
	if err != nil {
		return 0, structs.ServiceUsage{}, fmt.Errorf("failed services lookup: %w", err)
	}

	return serviceInstances.Index, results, nil
}

// KVUsage gives the last Raft index and the usage data of the KV entries.
func (s *Store) KVUsage() (uint64, KVUsage, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	kvs, err := firstUsageEntry(nil, tx, "kvs")
	if err != nil {
		return 0, KVUsage{}, fmt.Errorf("failed kvs lookup: %w", err)
	}

	usage := KVUsage{
		KVCount: kvs.Count,
	}
	results, err := compileEnterpriseKVUsage(tx, usage)
	if err != nil {
		return 0, KVUsage{}, fmt.Errorf("failed kvs lookup: %w", err)
	}

	return kvs.Index, results, nil
}

// ConfigEntryUsage gives the highest Raft index and the usage data of the
// config entries of each kind.
func (s *Store) ConfigEntryUsage() (uint64, ConfigEntryUsage, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	configEntries := make(map[string]int, len(structs.AllConfigEntryKinds))
	var maxIdx uint64
	for _, kind := range structs.AllConfigEntryKinds {
		configEntry, err := firstUsageEntry(nil, tx, configEntryUsageTableName(kind))
		if err != nil {
			return 0, ConfigEntryUsage{}, fmt.Errorf("failed config entry usage lookup: %w", err)
		}
		maxIdx = max(maxIdx, configEntry.Index)
		configEntries[kind] = configEntry.Count
	}
	usage := ConfigEntryUsage{
		ConfigByKind: configEntries,
	}
	results, err := compileEnterpriseConfigEntryUsage(tx, usage)
	if err != nil {
		return 0, ConfigEntryUsage{}, fmt.Errorf("failed config entry usage lookup: %w", err)
	}

	return maxIdx, results, nil
}

// firstUsageEntry gives the usage entry of the ID. When the store has no
// entry, it gives an entry with count 0, so that the result is not nil
// when the error is nil.
func firstUsageEntry(ws memdb.WatchSet, tx ReadTxn, id string) (*UsageEntry, error) {
	watch, usage, err := tx.FirstWatch(tableUsage, indexID, id)
	if err != nil {
		return nil, err
	}
	ws.Add(watch)

	if usage == nil {
		return &UsageEntry{ID: id, Count: 0}, nil
	}

	realUsage, ok := usage.(*UsageEntry)
	if !ok {
		return nil, fmt.Errorf("failed usage lookup: type %T is not *UsageEntry", usage)
	}

	return realUsage, nil
}

// billableServiceInstancesTableName gives the usage ID of the billable
// service instances.
func billableServiceInstancesTableName() string {
	return fmt.Sprintf("billable-%s", tableServices)
}
