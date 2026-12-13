// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	stdmaps "maps"
	"strings"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/hashicorp/go-multierror"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/connect"
	"github.com/infrashift/openmiso/agent/consul/discoverychain"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/lib/maps"
)

// errPermissiveModeNotAllowed is the error for a change to the permissive
// mutual TLS mode when the mesh config entry does not allow it.
//
// semscope: allow(NASA-P10-06) a sentinel error.
var errPermissiveModeNotAllowed = errors.New("cannot set MutualTLSMode=permissive because AllowEnablingPermissiveMutualTLS=false in the mesh config entry")

// protocolTCP is the name of the TCP protocol in the service graph.
const protocolTCP = "tcp"

// serviceGraphKinds gives the config entry kinds that make a discovery chain.
func serviceGraphKinds() []string {
	return []string{
		structs.ServiceRouter,
		structs.ServiceSplitter,
		structs.ServiceResolver,
	}
}

// isServiceGraphKind tells if the config entry kind makes a discovery chain.
func isServiceGraphKind(kind string) bool {
	switch kind {
	case structs.ServiceRouter, structs.ServiceSplitter, structs.ServiceResolver:
		return true
	}
	return false
}

// ConfigEntryLinkIndex is the memdb indexer for the services that a config
// entry of a discovery chain refers to.
type ConfigEntryLinkIndex struct{}

// discoveryChainConfigEntry is a config entry that refers to other services.
type discoveryChainConfigEntry interface {
	// ListRelatedServices gives the other services that the entry refers to.
	ListRelatedServices() []structs.ServiceID
}

// FromObject gives one index value for each service that the entry refers
// to.
func (s *ConfigEntryLinkIndex) FromObject(obj interface{}) (ok bool, vals [][]byte, err error) {
	entry, isEntry := obj.(structs.ConfigEntry)
	if !isEntry {
		return false, nil, errors.New("object is not a ConfigEntry")
	}

	dcEntry, isChain := entry.(discoveryChainConfigEntry)
	if !isChain {
		return false, nil, nil
	}

	linkedServices := dcEntry.ListRelatedServices()
	if len(linkedServices) == 0 {
		return false, nil, nil
	}

	vals = make([][]byte, 0, len(linkedServices))
	for _, linkedService := range linkedServices {
		vals = append(vals, []byte(linkedService.String()+"\x00"))
	}
	return true, vals, nil
}

// FromArgs gives the index value for one service ID.
func (s *ConfigEntryLinkIndex) FromArgs(args ...interface{}) ([]byte, error) {
	if len(args) != 1 {
		return nil, errors.New("must provide only a single argument")
	}
	arg, ok := args[0].(structs.ServiceID)
	if !ok {
		return nil, fmt.Errorf("argument must be a structs.ServiceID: %#v", args[0])
	}
	// The null character ends the value.
	return []byte(arg.String() + "\x00"), nil
}

// PrefixFromArgs gives the index value for one service ID without the null
// character at the end.
func (s *ConfigEntryLinkIndex) PrefixFromArgs(args ...interface{}) ([]byte, error) {
	val, err := s.FromArgs(args...)
	if err != nil {
		return nil, err
	}
	if len(val) > 0 {
		return val[:len(val)-1], nil
	}
	return val, nil
}

// ConfigEntries gives all the config entries for the snapshot.
func (s *Snapshot) ConfigEntries() ([]structs.ConfigEntry, error) {
	entries, err := s.tx.Get(tableConfigEntries, "id")
	if err != nil {
		return nil, err
	}

	var ret []structs.ConfigEntry
	for wrapped := entries.Next(); wrapped != nil; wrapped = entries.Next() {
		ret = append(ret, asType[structs.ConfigEntry](wrapped))
	}
	return ret, nil
}

// ConfigEntry restores one config entry from a snapshot.
func (s *Restore) ConfigEntry(c structs.ConfigEntry) error {
	return insertConfigEntryWithTxn(s.tx, c.GetRaftIndex().ModifyIndex, c)
}

// ConfigEntry gives the config entry with the kind and the name.
func (s *Store) ConfigEntry(ws memdb.WatchSet, kind, name string, entMeta *acl.EnterpriseMeta) (uint64, structs.ConfigEntry, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return configEntryTxn(tx, ws, kind, name, entMeta)
}

// configEntryTxn does the work of ConfigEntry in tx.
func configEntryTxn(tx ReadTxn, ws memdb.WatchSet, kind, name string, entMeta *acl.EnterpriseMeta) (uint64, structs.ConfigEntry, error) {
	idx := maxIndexTxn(tx, tableConfigEntries)

	watchCh, existing, err := tx.FirstWatch(tableConfigEntries, "id", configentry.NewKindName(kind, name, entMeta))
	if err != nil {
		return 0, nil, fmt.Errorf("failed config entry lookup: %w", err)
	}
	ws.Add(watchCh)
	if existing == nil {
		return idx, nil, nil
	}
	return idx, asType[structs.ConfigEntry](existing), nil
}

// ConfigEntries gives all the config entries.
func (s *Store) ConfigEntries(ws memdb.WatchSet, entMeta *acl.EnterpriseMeta) (uint64, []structs.ConfigEntry, error) {
	return s.ConfigEntriesByKind(ws, "", entMeta)
}

// ConfigEntriesByKind gives all the config entries of the kind. An empty
// kind gives all the config entries.
func (s *Store) ConfigEntriesByKind(ws memdb.WatchSet, kind string, entMeta *acl.EnterpriseMeta) (uint64, []structs.ConfigEntry, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return configEntriesByKindTxn(tx, ws, kind, entMeta)
}

// listDiscoveryChainNamesTxn gives the sorted names of the services that
// have a discovery chain entry. An override with a value adds an entry, and
// an override with a nil value removes the entry. Overrides of other kinds
// have no effect.
func listDiscoveryChainNamesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta acl.EnterpriseMeta,
) (uint64, []structs.ServiceName, error) {
	idx := maxIndexWatchTxn(tx, ws, tableConfigEntries)

	chainEntries := make(map[configentry.KindName]struct{})
	for _, kind := range serviceGraphKinds() {
		iter, err := getConfigEntryKindsWithTxn(tx, kind, &entMeta)
		if err != nil {
			return 0, nil, fmt.Errorf("failed config entry lookup: %w", err)
		}
		ws.Add(iter.WatchCh())

		for v := iter.Next(); v != nil; v = iter.Next() {
			chainEntries[configentry.NewKindNameForEntry(asType[structs.ConfigEntry](v))] = struct{}{}
		}
	}

	for kn, entry := range overrides {
		if !isServiceGraphKind(kn.Kind) {
			continue
		}
		if entry != nil {
			chainEntries[kn] = struct{}{}
		} else {
			delete(chainEntries, kn)
		}
	}

	seen := make(map[structs.ServiceName]struct{}, len(chainEntries))
	for kn := range chainEntries {
		seen[structs.NewServiceName(kn.Name, &kn.EnterpriseMeta)] = struct{}{}
	}
	results := maps.SliceOfKeys(seen)
	structs.ServiceList(results).Sort()
	return idx, results, nil
}

// configEntriesByKindTxn does the work of ConfigEntriesByKind in tx.
func configEntriesByKindTxn(tx ReadTxn, ws memdb.WatchSet, kind string, entMeta *acl.EnterpriseMeta) (uint64, []structs.ConfigEntry, error) {
	idx := maxIndexWatchTxn(tx, ws, tableConfigEntries)

	var iter memdb.ResultIterator
	var err error
	if kind != "" {
		iter, err = getConfigEntryKindsWithTxn(tx, kind, entMeta)
	} else {
		iter, err = getAllConfigEntriesWithTxn(tx, entMeta)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("failed config entry lookup: %w", err)
	}
	ws.Add(iter.WatchCh())

	var results []structs.ConfigEntry
	for v := iter.Next(); v != nil; v = iter.Next() {
		results = append(results, asType[structs.ConfigEntry](v))
	}
	return idx, results, nil
}

// configEntriesOfKindTxn gives the config entries of the kind as their own
// type T.
func configEntriesOfKindTxn[T structs.ConfigEntry](tx ReadTxn, kind string, entMeta *acl.EnterpriseMeta) ([]T, error) {
	_, entries, err := configEntriesByKindTxn(tx, nil, kind, entMeta)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(entries))
	for _, entry := range entries {
		out = append(out, asType[T](entry))
	}
	return out, nil
}

// EnsureConfigEntry writes the config entry. It adds a new entry or changes
// the stored entry.
func (s *Store) EnsureConfigEntry(idx uint64, conf structs.ConfigEntry) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := ensureConfigEntryTxn(tx, idx, false, conf); err != nil {
		return err
	}
	return tx.Commit()
}

// ensureConfigEntryTxn does the work of EnsureConfigEntry in tx. When
// statusUpdate is true, the status of conf replaces the stored status.
func ensureConfigEntryTxn(tx WriteTxn, idx uint64, statusUpdate bool, conf structs.ConfigEntry) error {
	assert.That(conf != nil, "ensureConfigEntryTxn needs a config entry")
	q := newConfigEntryQuery(conf)
	existing, err := tx.First(tableConfigEntries, indexID, q)
	if err != nil {
		return fmt.Errorf("failed configuration lookup: %w", err)
	}

	var existingConf structs.ConfigEntry
	raftIndex := conf.GetRaftIndex()
	if existing != nil {
		existingConf = asType[structs.ConfigEntry](existing)
		if mergeErr := mergeStoredConfigEntry(conf, existingConf, statusUpdate); mergeErr != nil {
			return mergeErr
		}
	} else {
		if !statusUpdate {
			setDefaultStatus(conf)
		}
		raftIndex.CreateIndex = idx
	}
	raftIndex.ModifyIndex = idx

	// The check errors have enough data for the caller.
	if graphErr := validateProposedConfigEntryInGraph(tx, q, conf, existingConf); graphErr != nil {
		return graphErr
	}
	if entErr := validateConfigEntryEnterprise(tx, conf); entErr != nil {
		return entErr
	}
	return insertConfigEntryWithTxn(tx, idx, conf)
}

// mergeStoredConfigEntry copies the create index and the status of the
// stored entry to conf, and lets conf change the stored entry if conf can.
func mergeStoredConfigEntry(conf, existing structs.ConfigEntry, statusUpdate bool) error {
	conf.GetRaftIndex().CreateIndex = existing.GetRaftIndex().CreateIndex

	if updatableConf, ok := conf.(structs.UpdatableConfigEntry); ok {
		if err := updatableConf.UpdateOver(existing); err != nil {
			return err
		}
	}
	if statusUpdate {
		return nil
	}
	if controlledConf, ok := conf.(structs.ControlledConfigEntry); ok {
		controlledConf.SetStatus(asType[structs.ControlledConfigEntry](existing).GetStatus())
	}
	return nil
}

// setDefaultStatus gives a new controlled entry its default status.
func setDefaultStatus(conf structs.ConfigEntry) {
	if controlledConf, ok := conf.(structs.ControlledConfigEntry); ok {
		controlledConf.SetStatus(controlledConf.DefaultStatus())
	}
}

// EnsureConfigEntryCAS writes the config entry only when the check index
// cidx is the index of the last change of the stored entry. A cidx of 0
// writes only when there is no stored entry.
func (s *Store) EnsureConfigEntryCAS(idx, cidx uint64, conf structs.ConfigEntry) (bool, error) {
	return s.ensureConfigEntryCAS(idx, cidx, false, conf)
}

// EnsureConfigEntryWithStatusCAS is EnsureConfigEntryCAS that also writes
// the status of the entry.
func (s *Store) EnsureConfigEntryWithStatusCAS(idx, cidx uint64, conf structs.ConfigEntry) (bool, error) {
	return s.ensureConfigEntryCAS(idx, cidx, true, conf)
}

// ensureConfigEntryCAS does the check-and-set write for the two CAS
// functions.
func (s *Store) ensureConfigEntryCAS(idx, cidx uint64, statusUpdate bool, conf structs.ConfigEntry) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := tx.First(tableConfigEntries, indexID, newConfigEntryQuery(conf))
	if err != nil {
		return false, fmt.Errorf("failed configuration lookup: %w", err)
	}
	if !casIndexMatches(existing, cidx) {
		return false, nil
	}

	if ensureErr := ensureConfigEntryTxn(tx, idx, statusUpdate, conf); ensureErr != nil {
		return false, ensureErr
	}

	err = tx.Commit()
	return err == nil, err
}

// casIndexMatches tells if the check index cidx lets a write change the
// stored entry. A cidx of 0 matches only when there is no stored entry.
func casIndexMatches(existing interface{}, cidx uint64) bool {
	if existing == nil {
		return cidx == 0
	}
	return cidx != 0 && cidx == asType[structs.ConfigEntry](existing).GetRaftIndex().ModifyIndex
}

// DeleteConfigEntryCAS deletes the config entry only when the check index
// cidx is the index of the last change of the stored entry. When there is no
// stored entry, it does nothing.
func (s *Store) DeleteConfigEntryCAS(idx, cidx uint64, conf structs.ConfigEntry) (bool, error) {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := tx.First(tableConfigEntries, indexID, newConfigEntryQuery(conf))
	if err != nil {
		return false, fmt.Errorf("failed config entry lookup: %w", err)
	}
	if existing == nil || asType[structs.ConfigEntry](existing).GetRaftIndex().ModifyIndex != cidx {
		return false, nil
	}

	if deleteErr := deleteConfigEntryTxn(
		tx,
		idx,
		conf.GetKind(),
		conf.GetName(),
		conf.GetEnterpriseMeta(),
	); deleteErr != nil {
		return false, deleteErr
	}

	err = tx.Commit()
	return err == nil, err
}

// DeleteConfigEntry deletes the config entry with the kind and the name.
func (s *Store) DeleteConfigEntry(idx uint64, kind, name string, entMeta *acl.EnterpriseMeta) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := deleteConfigEntryTxn(tx, idx, kind, name, entMeta); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteConfigEntryTxn does the work of DeleteConfigEntry in tx.
func deleteConfigEntryTxn(tx WriteTxn, idx uint64, kind, name string, entMeta *acl.EnterpriseMeta) error {
	q := configentry.NewKindName(kind, name, entMeta)
	existing, err := tx.First(tableConfigEntries, indexID, q)
	if err != nil {
		return fmt.Errorf("failed config entry lookup: %w", err)
	}
	if existing == nil {
		return nil
	}

	sn := structs.NewServiceName(name, entMeta)
	if linkErr := deleteGatewayLinksTxn(tx, idx, kind, sn); linkErr != nil {
		return linkErr
	}
	c := asType[structs.ConfigEntry](existing)
	if destErr := deleteDestinationTxn(tx, idx, c); destErr != nil {
		return destErr
	}

	// The check errors have enough data for the caller.
	if graphErr := validateProposedConfigEntryInGraph(tx, q, nil, c); graphErr != nil {
		return graphErr
	}

	if deleteErr := tx.Delete(tableConfigEntries, existing); deleteErr != nil {
		return fmt.Errorf("failed removing config entry: %w", deleteErr)
	}
	if indexErr := tx.Insert(tableIndex, &IndexEntry{Key: tableConfigEntries, Value: idx}); indexErr != nil {
		return fmt.Errorf("failed updating index: %w", indexErr)
	}

	if configEntryHasVirtualIP(c) {
		psn := structs.PeeredServiceName{ServiceName: sn}
		if vipErr := freeServiceVirtualIP(tx, idx, psn, nil); vipErr != nil {
			return fmt.Errorf("failed to clean up virtual IP for %q: %w", psn.String(), vipErr)
		}
	}
	return nil
}

// deleteGatewayLinksTxn removes the gateway-services rows of a terminating
// or ingress gateway. For an ingress gateway, it also removes the mesh
// topology rows.
func deleteGatewayLinksTxn(tx WriteTxn, idx uint64, kind string, sn structs.ServiceName) error {
	if kind != structs.TerminatingGateway && kind != structs.IngressGateway {
		return nil
	}
	if _, err := tx.DeleteAll(tableGatewayServices, indexGateway, sn); err != nil {
		return fmt.Errorf("failed to truncate gateway services table: %w", err)
	}
	if err := indexUpdateMaxTxn(tx, idx, tableGatewayServices); err != nil {
		return fmt.Errorf("failed updating gateway-services index: %w", err)
	}
	if kind != structs.IngressGateway {
		return nil
	}
	if _, err := tx.DeleteAll(tableMeshTopology, indexDownstream, sn); err != nil {
		return fmt.Errorf("failed to truncate %s table: %w", tableMeshTopology, err)
	}
	if err := indexUpdateMaxTxn(tx, idx, tableMeshTopology); err != nil {
		return fmt.Errorf("failed updating %s index: %w", tableMeshTopology, err)
	}
	return nil
}

// deleteDestinationTxn removes the gateway links and the kind name of the
// destination of a service-defaults entry.
func deleteDestinationTxn(tx WriteTxn, idx uint64, c structs.ConfigEntry) error {
	sd, ok := c.(*structs.ServiceConfigEntry)
	if !ok || sd.Destination == nil {
		return nil
	}

	serviceName := structs.NewServiceName(c.GetName(), c.GetEnterpriseMeta())
	gsKind, kindErr := GatewayServiceKind(tx, serviceName.Name, &serviceName.EnterpriseMeta)
	if kindErr != nil {
		return fmt.Errorf("failed to get gateway service kind for service %s: %w", serviceName.Name, kindErr)
	}
	if gsKind == structs.GatewayServiceKindDestination {
		gsKind = structs.GatewayServiceKindUnknown
	}
	if err := checkGatewayWildcardsAndUpdate(tx, idx, &serviceName, nil, gsKind); err != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", err)
	}
	if err := cleanupGatewayWildcards(tx, idx, serviceName, true); err != nil {
		return fmt.Errorf("failed to cleanup gateway mapping: %q: %w", serviceName.String(), err)
	}
	if err := checkGatewayAndUpdate(tx, idx, &serviceName, gsKind); err != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", err)
	}
	if err := cleanupKindServiceName(tx, idx, serviceName, structs.ServiceKindDestination); err != nil {
		return fmt.Errorf("failed to cleanup service name: %q: %w", serviceName.String(), err)
	}
	return nil
}

// insertConfigEntryWithTxn writes the config entry and the rows of the other
// tables that come from it.
func insertConfigEntryWithTxn(tx WriteTxn, idx uint64, conf structs.ConfigEntry) error {
	if conf == nil {
		return errors.New("cannot insert nil config entry")
	}

	kind := conf.GetKind()
	if kind == structs.TerminatingGateway || kind == structs.IngressGateway {
		if err := updateGatewayServices(tx, idx, conf, conf.GetEnterpriseMeta()); err != nil {
			return fmt.Errorf("failed to associate services to gateway: %w", err)
		}
	}

	switch kind {
	case structs.ServiceDefaults:
		if err := insertDestinationTxn(tx, idx, asType[*structs.ServiceConfigEntry](conf)); err != nil {
			return err
		}
	case structs.SamenessGroup:
		if err := checkSamenessGroup(tx, conf); err != nil {
			return err
		}
	}

	if err := assignConfigEntryVirtualIPTxn(tx, idx, conf); err != nil {
		return err
	}

	if err := tx.Insert(tableConfigEntries, conf); err != nil {
		return fmt.Errorf("failed inserting config entry: %w", err)
	}
	if err := indexUpdateMaxTxn(tx, idx, tableConfigEntries); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// insertDestinationTxn writes the gateway links and the kind name of the
// destination of a service-defaults entry.
func insertDestinationTxn(tx WriteTxn, idx uint64, conf *structs.ServiceConfigEntry) error {
	if conf.Destination == nil {
		return nil
	}

	sn := structs.ServiceName{Name: conf.GetName(), EnterpriseMeta: *conf.GetEnterpriseMeta()}
	gsKind, kindErr := GatewayServiceKind(tx, sn.Name, &sn.EnterpriseMeta)
	if kindErr != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", kindErr)
	}
	if gsKind == structs.GatewayServiceKindUnknown {
		gsKind = structs.GatewayServiceKindDestination
	}
	if err := checkGatewayWildcardsAndUpdate(tx, idx, &sn, nil, gsKind); err != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", err)
	}
	if err := checkGatewayAndUpdate(tx, idx, &sn, gsKind); err != nil {
		return fmt.Errorf("failed updating gateway mapping: %w", err)
	}
	if err := upsertKindServiceName(tx, idx, structs.ServiceKindDestination, sn); err != nil {
		return fmt.Errorf("failed to persist service name: %w", err)
	}
	return nil
}

// assignConfigEntryVirtualIPTxn gives the service of the config entry a
// virtual IP when the cluster supports virtual IPs and the entry needs one.
func assignConfigEntryVirtualIPTxn(tx WriteTxn, idx uint64, conf structs.ConfigEntry) error {
	supported, err := virtualIPsSupported(tx, nil)
	if err != nil {
		return err
	}
	if !supported || !configEntryHasVirtualIP(conf) {
		return nil
	}
	psn := structs.PeeredServiceName{ServiceName: structs.NewServiceName(conf.GetName(), conf.GetEnterpriseMeta())}
	_, err = assignServiceVirtualIP(tx, idx, psn)
	return err
}

// configEntryHasVirtualIP tells if the service of the config entry gets a
// virtual IP.
func configEntryHasVirtualIP(c structs.ConfigEntry) bool {
	if c == nil || c.GetName() == "" {
		return false
	}
	switch c.GetKind() {
	case structs.ServiceRouter, structs.ServiceResolver, structs.ServiceSplitter, structs.ServiceDefaults:
		return true
	case structs.ServiceIntentions:
		entMeta := c.GetEnterpriseMeta()
		return !strings.Contains(c.GetName(), "*") &&
			!strings.Contains(entMeta.NamespaceOrDefault(), "*") &&
			!strings.Contains(entMeta.PartitionOrDefault(), "*")
	}
	return false
}

// validateProposedConfigEntryInGraph checks that the service graph stays
// valid when newEntry replaces existingEntry. A nil newEntry is a delete.
// Call it before the write changes the config entries table.
//
// The error can be a *ConfigEntryGraphValidationError that the caller can
// correct.
func validateProposedConfigEntryInGraph(
	tx ReadTxn,
	kindName configentry.KindName,
	newEntry, existingEntry structs.ConfigEntry,
) error {
	var err error
	switch kindName.Kind {
	case structs.ProxyDefaults:
		if kindName.Name == structs.ProxyConfigGlobal {
			err = checkEntryMutualTLSMode(tx, kindName, newEntry, existingEntry)
		}
	case structs.ServiceDefaults:
		err = checkEntryMutualTLSMode(tx, kindName, newEntry, existingEntry)
	case structs.IngressGateway:
		err = checkGatewayClash(tx, kindName, structs.TerminatingGateway)
	case structs.TerminatingGateway:
		err = checkGatewayClash(tx, kindName, structs.IngressGateway)
	case structs.ServiceIntentions:
		if newEntry != nil {
			err = validateJWTProvidersExist(tx, kindName, newEntry)
		}
	case structs.JWTProvider:
		if newEntry == nil && existingEntry != nil {
			err = validateJWTProviderIsReferenced(tx, kindName, existingEntry)
		}
	case structs.ServiceRouter, structs.ServiceSplitter, structs.ServiceResolver,
		structs.SamenessGroup, structs.MeshConfig, structs.ExportedServices,
		structs.APIGateway, structs.BoundAPIGateway, structs.InlineCertificate,
		structs.HTTPRoute, structs.TCPRoute, structs.RateLimitIPConfig:
		// These kinds have no check of their own.
	default:
		return fmt.Errorf("unhandled kind %q during validation of %q", kindName.Kind, kindName.Name)
	}
	if err != nil {
		return err
	}
	return validateProposedConfigEntryInServiceGraph(tx, kindName, newEntry)
}

// mutualTLSModeOf gives the mutual TLS mode of a proxy-defaults or a
// service-defaults entry. The mode is empty for other entries and for nil.
func mutualTLSModeOf(entry structs.ConfigEntry) structs.MutualTLSMode {
	switch e := entry.(type) {
	case *structs.ProxyConfigEntry:
		if e != nil {
			return e.MutualTLSMode
		}
	case *structs.ServiceConfigEntry:
		if e != nil {
			return e.MutualTLSMode
		}
	}
	return ""
}

// checkEntryMutualTLSMode checks the mutual TLS mode of a new proxy-defaults
// or service-defaults entry against the mesh config entry. A delete has no
// mode, so it is always valid.
func checkEntryMutualTLSMode(tx ReadTxn, kindName configentry.KindName, newEntry, existingEntry structs.ConfigEntry) error {
	return checkMutualTLSMode(tx, kindName, mutualTLSModeOf(newEntry), mutualTLSModeOf(existingEntry))
}

// getExistingJWTProvidersByName gives the jwt-provider entries of the
// partition, by name.
func getExistingJWTProvidersByName(tx ReadTxn, kn configentry.KindName) (map[string]*structs.JWTProviderConfigEntry, error) {
	meta := acl.NewEnterpriseMetaWithPartition(kn.PartitionOrDefault(), acl.DefaultNamespaceName)

	providers, err := configEntriesOfKindTxn[*structs.JWTProviderConfigEntry](tx, structs.JWTProvider, &meta)
	if err != nil {
		return nil, err
	}

	providerNames := make(map[string]*structs.JWTProviderConfigEntry, len(providers))
	for _, entry := range providers {
		if _, ok := providerNames[entry.Name]; !ok {
			providerNames[entry.Name] = entry
		}
	}
	return providerNames, nil
}

// validateJWTProvider gives an error for each referenced provider that does
// not exist.
func validateJWTProvider(existingProviderNames map[string]*structs.JWTProviderConfigEntry, referencedProviderNames map[string]struct{}) error {
	var result error
	for referencedProvider := range referencedProviderNames {
		if _, found := existingProviderNames[referencedProvider]; !found {
			result = multierror.Append(result, fmt.Errorf("referenced JWT provider does not exist. Provider name: %s", referencedProvider)).ErrorOrNil()
		}
	}
	return result
}

// addJWTProviderNames adds the names of the providers to names.
func addJWTProviderNames(names map[string]struct{}, j *structs.IntentionJWTRequirement) {
	if j == nil {
		return
	}
	for _, provider := range j.Providers {
		names[provider.Name] = struct{}{}
	}
}

// getReferencedProviderNames gives the names of the JWT providers that the
// intention and its source permissions refer to.
func getReferencedProviderNames(j *structs.IntentionJWTRequirement, s []*structs.SourceIntention) map[string]struct{} {
	providerNames := make(map[string]struct{})
	addJWTProviderNames(providerNames, j)
	for _, src := range s {
		for _, perm := range src.Permissions {
			addJWTProviderNames(providerNames, perm.JWT)
		}
	}
	return providerNames
}

// validateJWTProviderIsReferenced gives an error when an intention refers
// to the jwt-provider that the write deletes. The check reads all the
// intentions of the partition, so only a delete does it.
func validateJWTProviderIsReferenced(tx ReadTxn, kn configentry.KindName, ce structs.ConfigEntry) error {
	meta := acl.NewEnterpriseMetaWithPartition(kn.PartitionOrDefault(), acl.DefaultNamespaceName)
	entry, ok := ce.(*structs.JWTProviderConfigEntry)
	if !ok {
		return fmt.Errorf("invalid jwt provider config entry: %T", ce)
	}

	_, ixnEntries, err := configEntriesByKindTxn(tx, nil, structs.ServiceIntentions, &meta)
	if err != nil {
		return err
	}
	return findJWTProviderNameReferences(ixnEntries, entry.Name)
}

// requirementHasProvider tells if the JWT settings refer to the provider.
func requirementHasProvider(j *structs.IntentionJWTRequirement, pName string) bool {
	if j == nil {
		return false
	}
	for _, prov := range j.Providers {
		if prov.Name == pName {
			return true
		}
	}
	return false
}

// intentionHasProvider tells if the intention or one of its source
// permissions refers to the provider.
func intentionHasProvider(ixn *structs.ServiceIntentionsConfigEntry, pName string) bool {
	if requirementHasProvider(ixn.JWT, pName) {
		return true
	}
	for _, s := range ixn.Sources {
		for _, perm := range s.Permissions {
			if requirementHasProvider(perm.JWT, pName) {
				return true
			}
		}
	}
	return false
}

// findJWTProviderNameReferences gives an error for the first intention that
// refers to the provider.
func findJWTProviderNameReferences(entries []structs.ConfigEntry, pName string) error {
	for _, entry := range entries {
		ixn, ok := entry.(*structs.ServiceIntentionsConfigEntry)
		if !ok {
			return fmt.Errorf("type %T is not a service intentions config entry", entry)
		}
		if intentionHasProvider(ixn, pName) {
			return fmt.Errorf("cannot delete jwt provider config entry referenced by an intention. Provider name: %s, intention name: %s", pName, ixn.Name)
		}
	}
	return nil
}

// validateJWTProvidersExist gives an error when the intention refers to a
// jwt-provider that does not exist. Each partition has few providers, so the
// check reads all of them.
func validateJWTProvidersExist(tx ReadTxn, kn configentry.KindName, ce structs.ConfigEntry) error {
	entry, ok := ce.(*structs.ServiceIntentionsConfigEntry)
	if !ok {
		return fmt.Errorf("invalid service intention config entry: %T", ce)
	}

	referencedProvidersNames := getReferencedProviderNames(entry.JWT, entry.Sources)
	if len(referencedProvidersNames) == 0 {
		return nil
	}

	jwtProvidersNames, err := getExistingJWTProvidersByName(tx, kn)
	if err != nil {
		return fmt.Errorf("failed retrieval of jwt config entries with err: %w", err)
	}
	return validateJWTProvider(jwtProvidersNames, referencedProvidersNames)
}

// checkMutualTLSMode checks the MutualTLSMode of a proxy-defaults or
// service-defaults entry against AllowEnablingPermissiveMutualTLS of the
// mesh config entry:
//
//   - When AllowEnablingPermissiveMutualTLS is true, all modes are valid.
//   - When AllowEnablingPermissiveMutualTLS is false, a change to the
//     permissive mode is not valid.
//
// A stored permissive mode that the write does not change stays valid.
func checkMutualTLSMode(tx ReadTxn, kindName configentry.KindName, newMode, existingMode structs.MutualTLSMode) error {
	// A mode that is not permissive is always valid. An unchanged mode is
	// valid too, so an entry can stay permissive after the mesh setting
	// changes to false.
	if newMode != structs.MutualTLSModePermissive || existingMode == newMode {
		return nil
	}

	// The mesh config entry is in the default namespace of the partition.
	metaInDefaultNS := acl.NewEnterpriseMetaWithPartition(kindName.PartitionOrDefault(), acl.DefaultNamespaceName)
	_, mesh, err := configEntryTxn(tx, nil, structs.MeshConfig, structs.MeshConfigMesh, &metaInDefaultNS)
	if err != nil {
		return fmt.Errorf("unable to validate MutualTLSMode against mesh config entry: %w", err)
	}

	if mesh == nil {
		return errPermissiveModeNotAllowed
	}
	meshConfig, ok := mesh.(*structs.MeshConfigEntry)
	if !ok {
		return fmt.Errorf("unable to validate MutualTLSMode: invalid type from mesh config entry lookup: %T", mesh)
	}
	if !meshConfig.AllowEnablingPermissiveMutualTLS {
		return errPermissiveModeNotAllowed
	}
	return nil
}

// checkGatewayClash gives an error when a gateway entry of the other kind
// has the same name.
func checkGatewayClash(tx ReadTxn, kindName configentry.KindName, otherKind string) error {
	_, entry, err := configEntryTxn(tx, nil, otherKind, kindName.Name, &kindName.EnterpriseMeta)
	if err != nil {
		return err
	}
	if entry != nil {
		return fmt.Errorf("cannot create a %q config entry with name %q, "+
			"a %q config entry with that name already exists", kindName.Kind, kindName.Name, otherKind)
	}
	return nil
}

// discoveryChainTargetsTxn gives the services in the local datacenter that
// are targets of the discovery chain of the service.
func (s *Store) discoveryChainTargetsTxn(tx ReadTxn, ws memdb.WatchSet, dc, service string, entMeta *acl.EnterpriseMeta) (uint64, []structs.ServiceName, error) {
	idx, targets, err := discoveryChainOriginalTargetsTxn(tx, ws, dc, service, entMeta)
	if err != nil {
		return 0, nil, err
	}

	var resp []structs.ServiceName
	for _, t := range targets {
		em := acl.NewEnterpriseMetaWithPartition(entMeta.PartitionOrDefault(), t.Namespace)
		target := structs.NewServiceName(t.Service, &em)

		// TODO: the response does not include targets in other datacenters.
		if t.Datacenter == dc {
			resp = append(resp, target)
		}
	}
	return idx, resp, nil
}

// chainCompileRequest gives the compile request for the discovery chain of
// the service in the datacenter.
func chainCompileRequest(sn structs.ServiceName, dc string) *discoverychain.CompileRequest {
	return &discoverychain.CompileRequest{
		ServiceName:          sn.Name,
		EvaluateInNamespace:  sn.NamespaceOrDefault(),
		EvaluateInPartition:  sn.PartitionOrDefault(),
		EvaluateInDatacenter: dc,
	}
}

// discoveryChainOriginalTargetsTxn gives all the targets of the discovery
// chain of the service.
func discoveryChainOriginalTargetsTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	dc, service string,
	entMeta *acl.EnterpriseMeta,
) (uint64, []*structs.DiscoveryTarget, error) {
	source := structs.NewServiceName(service, entMeta)
	idx, chain, _, err := serviceDiscoveryChainTxn(tx, ws, source.Name, entMeta, chainCompileRequest(source, dc))
	if err != nil {
		return 0, nil, fmt.Errorf("failed to fetch discovery chain for %q: %w", source.String(), err)
	}
	return idx, maps.SliceOfValues(chain.Targets), nil
}

// linkedChainNamesTxn gives the destination and all the services whose
// config entries refer to it, directly or through other entries.
func linkedChainNamesTxn(tx ReadTxn, ws memdb.WatchSet, destination structs.ServiceName) (map[structs.ServiceName]bool, error) {
	seenLink := map[structs.ServiceName]bool{destination: true}

	queue := []structs.ServiceName{destination}
	for len(queue) > 0 {
		// The link index gives the config entries that refer to a service.
		iter, err := tx.Get(tableConfigEntries, indexLink, queue[0].ToServiceID())
		if err != nil {
			return nil, err
		}
		ws.Add(iter.WatchCh())

		for raw := iter.Next(); raw != nil; raw = iter.Next() {
			entry := asType[structs.ConfigEntry](raw)
			sn := structs.NewServiceName(entry.GetName(), entry.GetEnterpriseMeta())
			if !seenLink[sn] {
				seenLink[sn] = true
				queue = append(queue, sn)
			}
		}
		queue = queue[1:]
	}
	return seenLink, nil
}

// chainTargetsService tells if a target of the chain of sn is the
// destination.
func chainTargetsService(chain *structs.CompiledDiscoveryChain, sn, destination structs.ServiceName) bool {
	for _, t := range chain.Targets {
		em := acl.NewEnterpriseMetaWithPartition(sn.PartitionOrDefault(), t.Namespace)
		if structs.NewServiceName(t.Service, &em).Matches(destination) {
			return true
		}
	}
	return false
}

// discoveryChainSourcesTxn gives the services whose discovery chains have
// the destination as a target.
func (s *Store) discoveryChainSourcesTxn(tx ReadTxn, ws memdb.WatchSet, dc string, destination structs.ServiceName) (uint64, []structs.ServiceName, error) {
	seenLink, err := linkedChainNamesTxn(tx, ws, destination)
	if err != nil {
		return 0, nil, err
	}

	var (
		maxIdx uint64 = 1
		resp   []structs.ServiceName
	)
	for sn := range seenLink {
		idx, chain, _, chainErr := serviceDiscoveryChainTxn(tx, ws, sn.Name, &sn.EnterpriseMeta, chainCompileRequest(sn, dc))
		if chainErr != nil {
			return 0, nil, fmt.Errorf("failed to fetch discovery chain for %q: %w", sn.String(), chainErr)
		}
		if chainTargetsService(chain, sn, destination) {
			maxIdx = max(maxIdx, idx)
			resp = append(resp, sn)
		}
	}
	return maxIdx, resp, nil
}

// graphCheck holds the state of one check of the service graph for a
// proposed config entry write.
type graphCheck struct {
	tx       ReadTxn
	kindName configentry.KindName
	newEntry structs.ConfigEntry

	// chains, ingress and intentions are the parts of the graph that the
	// write can change.
	chains     map[structs.ServiceID]struct{}
	ingress    []*structs.IngressGatewayConfigEntry
	intentions []*structs.ServiceIntentionsConfigEntry

	// strictIngress makes all ingress listeners use the protocol of their
	// services. A write of an ingress-gateway entry sets it.
	strictIngress bool

	overrides          map[configentry.KindName]structs.ConfigEntry
	protocols          map[structs.ServiceID]string
	topNodeTypes       map[structs.ServiceID]string
	exportsByPartition map[string]map[structs.ServiceName]struct{}
}

// validateProposedConfigEntryInServiceGraph compiles each discovery chain
// that the write can change, with the new entry in place. Then it checks the
// ingress gateways, the L7 intentions and the peer exports against the
// chains.
func validateProposedConfigEntryInServiceGraph(
	tx ReadTxn,
	kindName configentry.KindName,
	newEntry structs.ConfigEntry,
) error {
	switch kindName.Kind {
	case structs.ExportedServices:
		return validateExportedServicesEntry(tx, newEntry)
	case structs.MeshConfig:
		// The mesh config does not change the discovery chains.
		return nil
	}

	c := &graphCheck{
		tx:                 tx,
		kindName:           kindName,
		newEntry:           newEntry,
		chains:             make(map[structs.ServiceID]struct{}),
		overrides:          map[configentry.KindName]structs.ConfigEntry{kindName: newEntry},
		protocols:          make(map[structs.ServiceID]string),
		topNodeTypes:       make(map[structs.ServiceID]string),
		exportsByPartition: make(map[string]map[structs.ServiceName]struct{}),
	}
	done, err := c.collect()
	if err != nil || done {
		return err
	}
	c.addRelatedChains()
	for serviceID := range c.chains {
		if chainErr := c.compileChain(serviceID); chainErr != nil {
			return chainErr
		}
	}
	if ingressErr := c.checkIngress(); ingressErr != nil {
		return ingressErr
	}
	return c.checkIntentions()
}

// validateExportedServicesEntry checks that each service that the new
// exported-services entry exports to a peer has a discovery chain that is
// safe for peers. A delete has no check.
func validateExportedServicesEntry(tx ReadTxn, newEntry structs.ConfigEntry) error {
	if newEntry == nil {
		return nil
	}
	entry := asType[*structs.ExportedServicesConfigEntry](newEntry)

	serviceList, err := listServicesExportedToAnyPeerByConfigEntry(nil, tx, entry.EnterpriseMeta, map[configentry.KindName]structs.ConfigEntry{
		configentry.NewKindNameForEntry(entry): entry,
	})
	if err != nil {
		return err
	}
	for _, sn := range serviceList {
		if safeErr := validateChainIsPeerExportSafe(tx, sn, nil); safeErr != nil {
			return safeErr
		}
	}
	return nil
}

// collect finds the chains, the ingress gateways and the intentions that
// the write can change. When done is true, the write needs no more checks.
func (c *graphCheck) collect() (done bool, err error) {
	wildcardEntMeta := c.kindName.WithWildcardNamespace()

	switch c.kindName.Kind {
	case structs.SamenessGroup:
		return false, c.collectSamenessGroup(wildcardEntMeta)
	case structs.ProxyDefaults:
		return false, c.collectAll(wildcardEntMeta)
	case structs.ServiceIntentions:
		if c.newEntry == nil {
			return true, nil
		}
		c.intentions = append(c.intentions, asType[*structs.ServiceIntentionsConfigEntry](c.newEntry))
		return false, nil
	case structs.IngressGateway:
		if c.newEntry == nil {
			return true, nil
		}
		c.ingress = append(c.ingress, asType[*structs.IngressGatewayConfigEntry](c.newEntry))
		// A write of an ingress gateway gets the strict protocol check.
		c.strictIngress = true
		return false, nil
	default:
		return false, c.collectSingleChain(wildcardEntMeta)
	}
}

// addChainsOfKind adds the chain of each entry of the kind.
func (c *graphCheck) addChainsOfKind(kind string, entMeta *acl.EnterpriseMeta) error {
	_, entries, err := configEntriesByKindTxn(c.tx, nil, kind, entMeta)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		c.chains[structs.NewServiceID(entry.GetName(), entry.GetEnterpriseMeta())] = struct{}{}
	}
	return nil
}

// addAllIntentions adds all the service-intentions entries.
func (c *graphCheck) addAllIntentions(entMeta *acl.EnterpriseMeta) error {
	ixns, err := configEntriesOfKindTxn[*structs.ServiceIntentionsConfigEntry](c.tx, structs.ServiceIntentions, entMeta)
	if err != nil {
		return err
	}
	c.intentions = append(c.intentions, ixns...)
	return nil
}

// collectSamenessGroup adds the chain of each resolver, because each
// resolver can refer to a sameness group. Then it checks the members of the
// new sameness group against the other groups.
func (c *graphCheck) collectSamenessGroup(entMeta *acl.EnterpriseMeta) error {
	if err := c.addChainsOfKind(structs.ServiceResolver, entMeta); err != nil {
		return err
	}
	if c.newEntry == nil {
		return nil
	}
	return validateSamenessGroupMembers(c.tx, entMeta, asType[*structs.SamenessGroupConfigEntry](c.newEntry))
}

// collectAll adds each chain, each ingress gateway and each intention. A
// proxy-defaults entry can change all of them.
func (c *graphCheck) collectAll(entMeta *acl.EnterpriseMeta) error {
	for _, kind := range serviceGraphKinds() {
		if err := c.addChainsOfKind(kind, entMeta); err != nil {
			return err
		}
	}

	ingress, err := configEntriesOfKindTxn[*structs.IngressGatewayConfigEntry](c.tx, structs.IngressGateway, entMeta)
	if err != nil {
		return err
	}
	c.ingress = append(c.ingress, ingress...)
	return c.addAllIntentions(entMeta)
}

// collectSingleChain adds the chain of the entry, the chains and ingress
// gateways that refer to it, and all the intentions.
func (c *graphCheck) collectSingleChain(entMeta *acl.EnterpriseMeta) error {
	// The intentions of the service must have an L7 protocol when they have
	// L7 permissions.
	_, ixn, err := getServiceIntentionsConfigEntryTxn(c.tx, nil, c.kindName.Name, nil, &c.kindName.EnterpriseMeta)
	if err != nil {
		return err
	}
	if ixn != nil {
		c.intentions = append(c.intentions, ixn)
	}
	if ixnErr := c.addAllIntentions(entMeta); ixnErr != nil {
		return ixnErr
	}

	sid := structs.NewServiceID(c.kindName.Name, &c.kindName.EnterpriseMeta)
	c.chains[sid] = struct{}{}

	iter, err := c.tx.Get(tableConfigEntries, indexLink, sid)
	if err != nil {
		return err
	}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		entry := asType[structs.ConfigEntry](raw)
		switch entry.GetKind() {
		case structs.ServiceRouter, structs.ServiceSplitter, structs.ServiceResolver:
			c.chains[structs.NewServiceID(entry.GetName(), entry.GetEnterpriseMeta())] = struct{}{}
		case structs.IngressGateway:
			c.ingress = append(c.ingress, asType[*structs.IngressGatewayConfigEntry](entry))
		}
	}
	return nil
}

// samenessMembers records the group of each partition and each peer.
type samenessMembers struct {
	partitions map[string]string
	peers      map[string]string
}

// add records the members of the group. A member that is already in an
// other group gives an error.
func (m *samenessMembers) add(sg *structs.SamenessGroupConfigEntry) error {
	for _, member := range sg.AllMembers() {
		if member.Peer != "" {
			if prev, ok := m.peers[member.Peer]; ok {
				return fmt.Errorf("members can only belong to a single sameness group, but cluster peer %q is shared between groups %q and %q",
					member.Peer, prev, sg.Name,
				)
			}
			m.peers[member.Peer] = sg.Name
			continue
		}

		if prev, ok := m.partitions[member.Partition]; ok {
			return fmt.Errorf("members can only belong to a single sameness group, but partition %q is shared between groups %q and %q",
				member.Partition, prev, sg.Name,
			)
		}
		m.partitions[member.Partition] = sg.Name
	}
	return nil
}

// validateSamenessGroupMembers checks that no partition or peer is a member
// of two sameness groups. The new group replaces the stored group with the
// same name.
func validateSamenessGroupMembers(tx ReadTxn, entMeta *acl.EnterpriseMeta, entry *structs.SamenessGroupConfigEntry) error {
	groups, err := configEntriesOfKindTxn[*structs.SamenessGroupConfigEntry](tx, structs.SamenessGroup, entMeta)
	if err != nil {
		return err
	}

	exists := false
	for i := range groups {
		if groups[i].Name == entry.Name {
			groups[i] = entry
			exists = true
			break
		}
	}
	if !exists {
		groups = append(groups, entry)
	}

	members := samenessMembers{partitions: make(map[string]string), peers: make(map[string]string)}
	for _, sg := range groups {
		if addErr := members.add(sg); addErr != nil {
			return addErr
		}
	}
	return nil
}

// addRelatedChains adds the chains of the services of the ingress gateways
// and the destinations of the intentions.
func (c *graphCheck) addRelatedChains() {
	for _, ingress := range c.ingress {
		for _, svcID := range ingress.ListRelatedServices() {
			c.chains[svcID] = struct{}{}
		}
	}
	for _, ixn := range c.intentions {
		sn := ixn.DestinationServiceName()
		c.chains[sn.ToServiceID()] = struct{}{}
	}
}

// exportedServices gives the services that the partition exports, with the
// new entry in place. It keeps the result for each partition.
func (c *graphCheck) exportedServices(partition string) (map[structs.ServiceName]struct{}, error) {
	if exported, ok := c.exportsByPartition[partition]; ok {
		return exported, nil
	}
	entMeta := structs.NodeEnterpriseMetaInPartition(partition)
	exported, err := listAllExportedServices(nil, c.tx, c.overrides, *entMeta)
	if err != nil {
		return nil, err
	}
	c.exportsByPartition[partition] = exported
	return exported, nil
}

// compileChain compiles the chain of the service with the new entry in
// place and records its protocol and its top node type. A chain that a peer
// gets must stay safe for peers.
func (c *graphCheck) compileChain(serviceID structs.ServiceID) error {
	chain, err := testCompileDiscoveryChain(c.tx, serviceID.ID, c.overrides, &serviceID.EnterpriseMeta)
	if err != nil {
		return err
	}
	c.protocols[serviceID] = chain.Protocol
	c.topNodeTypes[serviceID] = chain.Nodes[chain.StartNode].Type

	// The write must not add a reference to an other datacenter or
	// partition to the chain of a service that a peer gets.
	exported, err := c.exportedServices(serviceID.PartitionOrDefault())
	if err != nil {
		return err
	}
	chainSvc := structs.NewServiceName(serviceID.ID, &serviceID.EnterpriseMeta)
	if _, ok := exported[chainSvc]; !ok {
		return nil
	}
	if safeErr := validateChainIsPeerExportSafe(c.tx, chainSvc, c.overrides); safeErr != nil {
		return safeErr
	}
	if structs.IsProtocolHTTPLike(chain.Protocol) {
		return nil
	}
	return c.checkL4TargetsUnchanged(serviceID, chainSvc, chain)
}

// checkL4TargetsUnchanged gives an error when the write adds a target with a
// new SPIFFE ID. The check is for the chain of an L4 service that a peer
// gets.
func (c *graphCheck) checkL4TargetsUnchanged(serviceID structs.ServiceID, chainSvc structs.ServiceName, chain *structs.CompiledDiscoveryChain) error {
	oldChain, err := testCompileDiscoveryChain(c.tx, serviceID.ID, nil, &serviceID.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("error compiling current discovery chain for %q: %w", chainSvc, err)
	}

	oldSpiffeIDs := convertTargetsToTestSpiffeIDs(oldChain)
	for id, targetID := range convertTargetsToTestSpiffeIDs(chain) {
		if _, exists := oldSpiffeIDs[id]; !exists {
			return fmt.Errorf("peer exported service %q uses protocol=%q and cannot introduce new discovery chain targets like %q",
				chainSvc, chain.Protocol, targetID,
			)
		}
	}
	return nil
}

// checkIngress checks the protocol of each service of each ingress
// listener.
func (c *graphCheck) checkIngress() error {
	for _, e := range c.ingress {
		for _, listener := range e.Listeners {
			if err := c.checkListener(e, listener); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkListener gives an error when a service of the listener has an other
// protocol. A TCP listener can have a service with an other protocol. For
// this, the top node of its chain must be a resolver, and the check must not
// be strict.
func (c *graphCheck) checkListener(e *structs.IngressGatewayConfigEntry, listener structs.IngressListener) error {
	expectedProto := listener.Protocol
	for _, service := range listener.Services {
		if service.Name == structs.WildcardSpecifier {
			continue
		}
		svcID := structs.NewServiceID(service.Name, &service.EnterpriseMeta)
		svcProto := c.protocols[svcID]
		if svcProto == expectedProto {
			continue
		}
		if !c.strictIngress && expectedProto == protocolTCP &&
			c.topNodeTypes[svcID] == structs.DiscoveryGraphNodeTypeResolver {
			continue
		}
		return fmt.Errorf(
			"service %q has protocol %q, which does not match defined listener protocol %q "+
				"of ingress gateway %q on port %d. "+
				"Set the same protocol in the service-defaults of the service and on the listener",
			svcID.String(),
			svcProto,
			expectedProto,
			e.Name,
			listener.Port,
		)
	}
	return nil
}

// checkIntentions checks that each intention with L7 permissions has an
// HTTP destination.
func (c *graphCheck) checkIntentions() error {
	for _, e := range c.intentions {
		if e.HasWildcardDestination() || !e.HasAnyPermissions() {
			continue
		}
		sn := e.DestinationServiceName()
		svcID := sn.ToServiceID()
		svcProto := c.protocols[svcID]
		if !structs.IsProtocolHTTPLike(svcProto) {
			return fmt.Errorf(
				"service %q has protocol %q, which is incompatible with L7 intentions permissions",
				svcID.String(),
				svcProto,
			)
		}
	}
	return nil
}

// emptyOrMatchesEntryPartition tells if the partition is empty or is the
// partition of the entry.
func emptyOrMatchesEntryPartition(entry structs.ConfigEntry, found string) bool {
	if found == "" {
		return true
	}
	return acl.EqualPartitions(entry.GetEnterpriseMeta().PartitionOrEmpty(), found)
}

// validateChainIsPeerExportSafe gives an error when the discovery chain of
// the exported service refers to an other datacenter or partition. A
// redirect to a peer also gives an error.
func validateChainIsPeerExportSafe(
	tx ReadTxn,
	exportedSvc structs.ServiceName,
	overrides map[configentry.KindName]structs.ConfigEntry,
) error {
	_, chainEntries, err := readDiscoveryChainConfigEntriesTxn(tx, nil, exportedSvc.Name, overrides, &exportedSvc.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("error reading discovery chain for %q during config entry validation: %w", exportedSvc, err)
	}

	for _, e := range chainEntries.Routers {
		if routerErr := checkRouterPeerExportSafe(e, exportedSvc); routerErr != nil {
			return routerErr
		}
	}
	for _, e := range chainEntries.Splitters {
		for _, split := range e.Splits {
			if !emptyOrMatchesEntryPartition(e, split.Partition) {
				return fmt.Errorf("peer exported service %q contains cross-partition split destination", exportedSvc)
			}
		}
	}
	for _, e := range chainEntries.Resolvers {
		if resolverErr := checkResolverPeerExportSafe(e, exportedSvc); resolverErr != nil {
			return resolverErr
		}
	}
	return nil
}

// checkRouterPeerExportSafe gives an error for a route to an other
// partition.
func checkRouterPeerExportSafe(e *structs.ServiceRouterConfigEntry, exportedSvc structs.ServiceName) error {
	for _, route := range e.Routes {
		if route.Destination != nil && !emptyOrMatchesEntryPartition(e, route.Destination.Partition) {
			return fmt.Errorf("peer exported service %q contains cross-partition route destination", exportedSvc)
		}
	}
	return nil
}

// checkResolverPeerExportSafe gives an error for a redirect to an other
// datacenter, peer or partition, and for a failover to an other datacenter.
// A failover to a peer or a partition is valid, because a sameness group
// failover does the same. Mesh gateways ignore it.
func checkResolverPeerExportSafe(e *structs.ServiceResolverConfigEntry, exportedSvc structs.ServiceName) error {
	if r := e.Redirect; r != nil {
		switch {
		case r.Datacenter != "":
			return fmt.Errorf("peer exported service %q contains cross-datacenter resolver redirect", exportedSvc)
		case r.Peer != "":
			return fmt.Errorf("peer exported service %q contains cross-peer resolver redirect", exportedSvc)
		case !emptyOrMatchesEntryPartition(e, r.Partition):
			return fmt.Errorf("peer exported service %q contains cross-partition resolver redirect", exportedSvc)
		}
	}
	for _, failover := range e.Failover {
		if len(failover.Datacenters) > 0 {
			return fmt.Errorf("peer exported service %q contains cross-datacenter failover", exportedSvc)
		}
		for _, t := range failover.Targets {
			if t.Datacenter != "" {
				return fmt.Errorf("peer exported service %q contains cross-datacenter failover", exportedSvc)
			}
		}
	}
	return nil
}

// testCompileDiscoveryChain compiles the discovery chain with the overrides
// in place to see if the chain stays valid. The overrides replace the stored
// entries with the same kind and name. A nil override is a deleted entry.
// A compile error stops the write of the config entry.
func testCompileDiscoveryChain(
	tx ReadTxn,
	chainName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (*structs.CompiledDiscoveryChain, error) {
	_, speculativeEntries, err := readDiscoveryChainConfigEntriesTxn(tx, nil, chainName, overrides, entMeta)
	if err != nil {
		return nil, err
	}

	// The datacenter and the trust domain do not change the parts of the
	// graph that the checks use.
	// TODO: errors for the user can show "dc1" and this trust domain.
	req := discoverychain.CompileRequest{
		ServiceName:           chainName,
		EvaluateInNamespace:   entMeta.NamespaceOrDefault(),
		EvaluateInPartition:   entMeta.PartitionOrDefault(),
		EvaluateInDatacenter:  "dc1",
		EvaluateInTrustDomain: dummyTrustDomain,
		Entries:               speculativeEntries,
	}
	return discoverychain.Compile(req)
}

// ServiceDiscoveryChain reads the config entries of the discovery chain of
// the service and compiles the chain with req.
func (s *Store) ServiceDiscoveryChain(
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
	req *discoverychain.CompileRequest,
) (uint64, *structs.CompiledDiscoveryChain, *configentry.DiscoveryChainSet, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return serviceDiscoveryChainTxn(tx, ws, serviceName, entMeta, req)
}

// serviceDiscoveryChainTxn does the work of ServiceDiscoveryChain in tx. It
// does not change req.
func serviceDiscoveryChainTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
	req *discoverychain.CompileRequest,
) (index uint64, chain *structs.CompiledDiscoveryChain, entries *configentry.DiscoveryChainSet, err error) {
	assert.That(req != nil, "serviceDiscoveryChainTxn needs a compile request")
	index, entries, err = readDiscoveryChainConfigEntriesTxn(tx, ws, serviceName, nil, entMeta)
	if err != nil {
		return 0, nil, nil, err
	}
	compile := *req
	compile.Entries = entries

	_, config, err := caConfigTxn(tx, ws)
	if err != nil {
		return 0, nil, nil, err
	}
	if config == nil {
		return 0, nil, nil, errors.New("no cluster ca config setup")
	}

	// The trust domain comes from the stored cluster ID.
	signingID := connect.SpiffeIDSigningForCluster(config.ClusterID)
	if signingID == nil {
		// A cluster with a CA always has a trust domain. Check it all the
		// same.
		return 0, nil, nil, errors.New("no cluster trust domain setup")
	}
	compile.EvaluateInTrustDomain = signingID.Host()

	if vipErr := addChainVirtualIPsTxn(tx, structs.NewServiceName(serviceName, entMeta), &compile); vipErr != nil {
		return 0, nil, nil, vipErr
	}

	chain, err = discoverychain.Compile(compile)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("failed to compile discovery chain: %w", err)
	}
	return index, chain, entries, nil
}

// addChainVirtualIPsTxn adds the virtual IPs of the service to the compile
// request.
func addChainVirtualIPsTxn(tx ReadTxn, sn structs.ServiceName, compile *discoverychain.CompileRequest) error {
	serviceVIPEntry, err := serviceVIPsTxn(tx, structs.PeeredServiceName{ServiceName: sn})
	if err != nil {
		return err
	}
	if serviceVIPEntry == nil {
		return nil
	}

	assignedIP, err := serviceVIPEntry.IPWithOffset()
	if err != nil {
		return err
	}
	compile.AutoVirtualIPs = []string{assignedIP}
	compile.ManualVirtualIPs = make([]string, len(serviceVIPEntry.ManualIPs))
	copy(compile.ManualVirtualIPs, serviceVIPEntry.ManualIPs)
	return nil
}

// ReadResolvedServiceConfigEntries gives the proxy-defaults entry, the
// service-defaults entry of the service and the service-defaults entries of
// its upstreams. The upstreams are upstreamIDs and the upstream overrides of
// the service-defaults entry. Without upstreamIDs, it gives the upstreams
// only for a proxy in transparent mode.
func (s *Store) ReadResolvedServiceConfigEntries(
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
	upstreamIDs []structs.ServiceID,
	proxyMode structs.ProxyMode,
) (uint64, *configentry.ResolvedServiceConfigSet, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	var res configentry.ResolvedServiceConfigSet

	// The caller can calculate the mode again. This function uses it to know
	// if it must read the implicit upstreams.
	maxIndex, proxyConf, err := getProxyConfigEntryTxn(tx, ws, structs.ProxyConfigGlobal, nil, entMeta)
	if err != nil {
		return 0, nil, err
	}
	var inferredProxyMode structs.ProxyMode
	if proxyConf != nil {
		res.AddProxyDefaults(proxyConf)
		inferredProxyMode = proxyConf.Mode
	}

	index, serviceConf, err := getServiceConfigEntryTxn(tx, ws, serviceName, nil, entMeta)
	if err != nil {
		return 0, nil, err
	}
	maxIndex = max(maxIndex, index)
	if serviceConf != nil {
		res.AddServiceDefaults(serviceConf)
		if serviceConf.Mode != structs.ProxyModeDefault {
			inferredProxyMode = serviceConf.Mode
		}
	}

	// A mode that only a config entry sets is not in proxyMode, because the
	// request does not use the resolved value. So check both.
	tproxy := proxyMode == structs.ProxyModeTransparent || inferredProxyMode == structs.ProxyModeTransparent

	// Without upstreams in the proxy registration, only a transparent proxy
	// gets the upstream config. Other proxies have no upstreams.
	if len(upstreamIDs) == 0 && !tproxy {
		return maxIndex, &res, nil
	}

	for upstream := range resolvedUpstreams(upstreamIDs, serviceConf) {
		index, entry, upErr := getServiceConfigEntryTxn(tx, ws, upstream.ID, nil, &upstream.EnterpriseMeta)
		if upErr != nil {
			return 0, nil, upErr
		}
		maxIndex = max(maxIndex, index)
		if entry != nil {
			res.AddServiceDefaults(entry)
		}
	}
	return maxIndex, &res, nil
}

// resolvedUpstreams gives the upstreams of the proxy registration and the
// local upstream overrides of the service-defaults entry. Peer services
// have no service-defaults entries.
func resolvedUpstreams(upstreamIDs []structs.ServiceID, serviceConf *structs.ServiceConfigEntry) map[structs.ServiceID]struct{} {
	seenUpstreams := make(map[structs.ServiceID]struct{}, len(upstreamIDs))
	for _, sid := range upstreamIDs {
		seenUpstreams[sid] = struct{}{}
	}

	if serviceConf == nil || serviceConf.UpstreamConfig == nil {
		return seenUpstreams
	}
	for _, override := range serviceConf.UpstreamConfig.Overrides {
		if override.Name == "" || override.Peer != "" {
			continue
		}
		seenUpstreams[override.PeeredServiceName().ServiceName.ToServiceID()] = struct{}{}
	}
	return seenUpstreams
}

// ReadDiscoveryChainConfigEntries gives all the config entries of the
// discovery chain of the service. The caller must make the graph from them.
func (s *Store) ReadDiscoveryChainConfigEntries(
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
) (uint64, *configentry.DiscoveryChainSet, error) {
	return s.readDiscoveryChainConfigEntries(ws, serviceName, nil, entMeta)
}

// readDiscoveryChainConfigEntries is ReadDiscoveryChainConfigEntries with
// overrides. An override replaces the stored entry with the same kind and
// name, and a nil override is a deleted entry. The function does not change
// overrides.
func (s *Store) readDiscoveryChainConfigEntries(
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *configentry.DiscoveryChainSet, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()
	return readDiscoveryChainConfigEntriesTxn(tx, ws, serviceName, overrides, entMeta)
}

// chainReader holds the state of one read of the config entries of a
// discovery chain. Each todo set is a work queue. The reader always reads a
// splitter and a resolver as a pair. Most chains need both.
type chainReader struct {
	tx        ReadTxn
	ws        memdb.WatchSet
	overrides map[configentry.KindName]structs.ConfigEntry
	res       *configentry.DiscoveryChainSet

	sid           structs.ServiceID
	peerPartition string

	todoSplitters map[structs.ServiceID]struct{}
	todoResolvers map[structs.ServiceID]struct{}
	todoDefaults  map[structs.ServiceID]struct{}
	todoPeers     map[string]struct{}

	maxIdx uint64
}

// readDiscoveryChainConfigEntriesTxn does the work of
// readDiscoveryChainConfigEntries in tx.
func readDiscoveryChainConfigEntriesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *configentry.DiscoveryChainSet, error) {
	r := &chainReader{
		tx:            tx,
		ws:            ws,
		overrides:     overrides,
		res:           configentry.NewDiscoveryChainSet(),
		sid:           structs.NewServiceID(serviceName, entMeta),
		peerPartition: entMeta.PartitionOrDefault(),
		todoSplitters: make(map[structs.ServiceID]struct{}),
		todoResolvers: make(map[structs.ServiceID]struct{}),
		todoDefaults:  make(map[structs.ServiceID]struct{}),
		todoPeers:     make(map[string]struct{}),
	}
	// Each step needs the service and proxy defaults.
	r.todoDefaults[r.sid] = struct{}{}

	if err := r.readAll(); err != nil {
		return 0, nil, err
	}

	// The maps hold nil for each entry that does not exist. Remove them.
	deleteNilValues(r.res.Routers)
	deleteNilValues(r.res.Splitters)
	deleteNilValues(r.res.Resolvers)
	deleteNilValues(r.res.Services)
	return r.maxIdx, r.res, nil
}

// readAll reads the router, the splitters, the resolvers, the defaults and
// the peers, in this order.
func (r *chainReader) readAll() error {
	if err := r.readRouter(); err != nil {
		return err
	}
	if err := r.readSplitters(); err != nil {
		return err
	}
	if err := r.readResolvers(); err != nil {
		return err
	}
	if err := r.readDefaults(); err != nil {
		return err
	}
	return r.readPeers()
}

// deleteNilValues removes the nil values from the map.
func deleteNilValues[K comparable, V any](m map[K]*V) {
	stdmaps.DeleteFunc(m, func(_ K, v *V) bool { return v == nil })
}

// see records the index of a read.
func (r *chainReader) see(idx uint64) {
	r.maxIdx = max(r.maxIdx, idx)
}

// readRouter reads the router of the chain. A chain has at most one router.
func (r *chainReader) readRouter() error {
	idx, router, err := getRouterConfigEntryTxn(r.tx, r.ws, r.sid.ID, r.overrides, &r.sid.EnterpriseMeta)
	if err != nil {
		return err
	}
	r.see(idx)

	if router == nil {
		// The next step of the chain is the splitter.
		r.todoSplitters[r.sid] = struct{}{}
		return nil
	}
	r.res.Routers[r.sid] = router
	for _, svc := range router.ListRelatedServices() {
		r.todoSplitters[svc] = struct{}{}
	}
	return nil
}

// readSplitters reads the splitters of the queue. Each splitter adds its
// resolver and the splitters of its splits to the queues.
func (r *chainReader) readSplitters() error {
	for len(r.todoSplitters) > 0 {
		splitID := anyKey(r.todoSplitters)
		delete(r.todoSplitters, splitID)

		if _, ok := r.res.Splitters[splitID]; ok {
			continue
		}
		// A splitter needs the defaults too.
		r.todoDefaults[splitID] = struct{}{}

		idx, splitter, err := getSplitterConfigEntryTxn(r.tx, r.ws, splitID.ID, r.overrides, &splitID.EnterpriseMeta)
		if err != nil {
			return err
		}
		r.see(idx)

		// The next step of the chain is the resolver.
		r.res.Splitters[splitID] = splitter
		r.todoResolvers[splitID] = struct{}{}
		if splitter == nil {
			continue
		}
		for _, svc := range splitter.ListRelatedServices() {
			// A service without a splitter adds a resolver on the next pass.
			r.todoSplitters[svc] = struct{}{}
		}
	}
	return nil
}

// addSamenessGroup records the sameness group and adds its peers and the
// resolvers of its partition members to the queues. The chain keeps the
// name and the namespace of the resolver.
func (r *chainReader) addSamenessGroup(sg *structs.SamenessGroupConfigEntry, resolverID structs.ServiceID) {
	if sg == nil {
		return
	}
	r.res.SamenessGroups[sg.Name] = sg

	for _, peer := range sg.RelatedPeers() {
		r.todoPeers[peer] = struct{}{}
	}
	for _, m := range sg.AllMembers() {
		if m.Peer != "" {
			continue
		}
		em := acl.NewEnterpriseMetaWithPartition(m.Partition, resolverID.NamespaceOrDefault())
		r.todoResolvers[structs.NewServiceID(resolverID.ID, &em)] = struct{}{}
	}
}

// readResolvers reads the resolvers of the queue.
func (r *chainReader) readResolvers() error {
	for len(r.todoResolvers) > 0 {
		resolverID := anyKey(r.todoResolvers)
		delete(r.todoResolvers, resolverID)

		if _, ok := r.res.Resolvers[resolverID]; ok {
			continue
		}
		if err := r.readResolver(resolverID); err != nil {
			return err
		}
	}
	return nil
}

// readResolver reads one resolver. When there is no resolver, the default
// sameness group of its partition applies. A resolver adds its related services,
// peers and sameness groups to the queues.
func (r *chainReader) readResolver(resolverID structs.ServiceID) error {
	// A resolver needs the defaults too.
	r.todoDefaults[resolverID] = struct{}{}

	idx, resolver, err := getResolverConfigEntryTxn(r.tx, r.ws, resolverID.ID, r.overrides, &resolverID.EnterpriseMeta)
	if err != nil {
		return err
	}
	r.see(idx)
	r.res.Resolvers[resolverID] = resolver

	if resolver == nil {
		sgIdx, sg, sgErr := getDefaultSamenessGroup(r.tx, r.ws, resolverID.PartitionOrDefault())
		if sgErr != nil {
			return sgErr
		}
		r.see(sgIdx)
		r.addSamenessGroup(sg, resolverID)
		if resolverID == r.sid {
			r.res.DefaultSamenessGroup = sg
		}
		return nil
	}

	for _, svc := range resolver.ListRelatedServices() {
		r.todoResolvers[svc] = struct{}{}
	}
	for _, peer := range resolver.RelatedPeers() {
		r.todoPeers[peer] = struct{}{}
	}

	// The reader gets the sameness groups here, because it needs the
	// resolvers of the other partitions of the local datacenter.
	for _, sgName := range resolver.RelatedSamenessGroups() {
		if _, ok := r.res.SamenessGroups[sgName]; ok {
			continue
		}
		sgIdx, entry, sgErr := getSamenessGroupConfigEntryTxn(r.tx, r.ws, sgName, r.overrides, r.peerPartition)
		if sgErr != nil {
			return sgErr
		}
		r.see(sgIdx)
		r.addSamenessGroup(entry, resolverID)
	}
	return nil
}

// readDefaults reads the proxy-defaults entry of each partition and the
// service-defaults entry of each service of the queue.
func (r *chainReader) readDefaults() error {
	for len(r.todoDefaults) > 0 {
		svcID := anyKey(r.todoDefaults)
		delete(r.todoDefaults, svcID)

		if _, ok := r.res.Services[svcID]; ok {
			continue
		}

		if _, ok := r.res.ProxyDefaults[svcID.PartitionOrDefault()]; !ok {
			idx, proxy, err := getProxyConfigEntryTxn(r.tx, r.ws, structs.ProxyConfigGlobal, r.overrides, &svcID.EnterpriseMeta)
			if err != nil {
				return err
			}
			r.see(idx)
			if proxy != nil {
				r.res.ProxyDefaults[proxy.PartitionOrDefault()] = proxy
			}
		}

		idx, entry, err := getServiceConfigEntryTxn(r.tx, r.ws, svcID.ID, r.overrides, &svcID.EnterpriseMeta)
		if err != nil {
			return err
		}
		r.see(idx)
		r.res.Services[svcID] = entry
	}
	return nil
}

// readPeers reads the peerings that the chain refers to.
func (r *chainReader) readPeers() error {
	peerEntMeta := structs.DefaultEnterpriseMetaInPartition(r.peerPartition)
	for peerName := range r.todoPeers {
		q := Query{
			Value:          peerName,
			EnterpriseMeta: *peerEntMeta,
		}
		idx, entry, err := peeringReadTxn(r.tx, r.ws, q)
		if err != nil {
			return err
		}
		r.see(idx)
		r.res.Peers[peerName] = entry
	}
	return nil
}

// anyKey gives a key of the map. The map must not be empty. It lets a map
// be a work queue.
func anyKey(m map[structs.ServiceID]struct{}) structs.ServiceID {
	assert.That(len(m) > 0, "anyKey needs a map that is not empty")
	for k := range m {
		return k
	}
	return structs.ServiceID{}
}

// configEntryOfKindWithOverridesTxn gives the config entry of the kind and
// the name as its own type T. When overrides has the kind and the name, the
// index is 0 and the entry is the override, which can be nil.
func configEntryOfKindWithOverridesTxn[T structs.ConfigEntry](
	tx ReadTxn,
	ws memdb.WatchSet,
	kind, name string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (idx uint64, typed T, err error) {
	idx, entry, err := configEntryWithOverridesTxn(tx, ws, kind, name, overrides, entMeta)
	if err != nil || entry == nil {
		return idx, typed, err
	}

	typed, ok := entry.(T)
	if !ok {
		return 0, typed, fmt.Errorf("invalid service config type %T", entry)
	}
	return idx, typed, nil
}

// getProxyConfigEntryTxn gives a proxy-defaults entry, with the overrides of
// configEntryOfKindWithOverridesTxn.
func getProxyConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	name string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ProxyConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ProxyConfigEntry](tx, ws, structs.ProxyDefaults, name, overrides, entMeta)
}

// getServiceConfigEntryTxn gives a service-defaults entry, with the
// overrides of configEntryOfKindWithOverridesTxn.
func getServiceConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ServiceConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ServiceConfigEntry](tx, ws, structs.ServiceDefaults, serviceName, overrides, entMeta)
}

// getRouterConfigEntryTxn gives a service-router entry, with the overrides
// of configEntryOfKindWithOverridesTxn.
func getRouterConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ServiceRouterConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ServiceRouterConfigEntry](tx, ws, structs.ServiceRouter, serviceName, overrides, entMeta)
}

// getSplitterConfigEntryTxn gives a service-splitter entry, with the
// overrides of configEntryOfKindWithOverridesTxn.
func getSplitterConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ServiceSplitterConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ServiceSplitterConfigEntry](tx, ws, structs.ServiceSplitter, serviceName, overrides, entMeta)
}

// getResolverConfigEntryTxn gives a service-resolver entry, with the
// overrides of configEntryOfKindWithOverridesTxn.
func getResolverConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ServiceResolverConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ServiceResolverConfigEntry](tx, ws, structs.ServiceResolver, serviceName, overrides, entMeta)
}

// getServiceIntentionsConfigEntryTxn gives a service-intentions entry, with
// the overrides of configEntryOfKindWithOverridesTxn.
func getServiceIntentionsConfigEntryTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	name string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, *structs.ServiceIntentionsConfigEntry, error) {
	return configEntryOfKindWithOverridesTxn[*structs.ServiceIntentionsConfigEntry](tx, ws, structs.ServiceIntentions, name, overrides, entMeta)
}

// configEntryWithOverridesTxn gives the config entry of the kind and the
// name. When overrides has the kind and the name, the index is 0 and the
// entry is the override. A nil override is a deleted entry.
func configEntryWithOverridesTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	kind string,
	name string,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta *acl.EnterpriseMeta,
) (uint64, structs.ConfigEntry, error) {
	if len(overrides) > 0 {
		kn := configentry.NewKindName(kind, name, entMeta)
		if entry, ok := overrides[kn]; ok {
			return 0, entry, nil
		}
	}
	return configEntryTxn(tx, ws, kind, name, entMeta)
}

// protocolForService gives the protocol of the service in the service
// graph, from the proxy-defaults and service-defaults entries.
func protocolForService(
	tx ReadTxn,
	ws memdb.WatchSet,
	svc structs.ServiceName,
) (maxIdx uint64, protocol string, err error) {
	maxIdx, proxyConfig, err := getProxyConfigEntryTxn(tx, ws, structs.ProxyConfigGlobal, nil, &svc.EnterpriseMeta)
	if err != nil {
		return 0, "", err
	}

	idx, serviceDefaults, err := getServiceConfigEntryTxn(tx, ws, svc.Name, nil, &svc.EnterpriseMeta)
	if err != nil {
		return 0, "", err
	}
	maxIdx = max(maxIdx, idx)

	entries := configentry.NewDiscoveryChainSet()
	if proxyConfig != nil {
		entries.AddEntries(proxyConfig)
	}
	if serviceDefaults != nil {
		entries.AddEntries(serviceDefaults)
	}
	req := discoverychain.CompileRequest{
		ServiceName:          svc.Name,
		EvaluateInNamespace:  svc.NamespaceOrDefault(),
		EvaluateInPartition:  svc.PartitionOrDefault(),
		EvaluateInDatacenter: "dc1",
		// The trust domain does not change the protocol.
		EvaluateInTrustDomain: dummyTrustDomain,
		Entries:               entries,
	}
	chain, err := discoverychain.Compile(req)
	if err != nil {
		return 0, "", err
	}
	return maxIdx, chain.Protocol, nil
}

// The trust domains of the test compiles. They are not real trust domains.
const (
	dummyTrustDomain     = "b6fc9da3-03d4-4b5a-9134-c045e9b20152.miso"
	dummyPeerTrustDomain = "4945bd44-b427-4cf5-b19a-5f54b195bf6e.miso"
)

// newConfigEntryQuery gives the kind and name query for the config entry.
func newConfigEntryQuery(c structs.ConfigEntry) configentry.KindName {
	return configentry.NewKindName(c.GetKind(), c.GetName(), c.GetEnterpriseMeta())
}

// ConfigEntryKindQuery is the query for the config entries of a kind.
type ConfigEntryKindQuery struct {
	Kind string
	acl.EnterpriseMeta
}

// NamespaceOrDefault gives the namespace of the query. The method of
// acl.EnterpriseMeta has a pointer receiver, so the query needs its own.
func (q ConfigEntryKindQuery) NamespaceOrDefault() string {
	return q.EnterpriseMeta.NamespaceOrDefault()
}

// PartitionOrDefault gives the partition of the query. The method of
// acl.EnterpriseMeta has a pointer receiver, so the query needs its own.
func (q ConfigEntryKindQuery) PartitionOrDefault() string {
	return q.EnterpriseMeta.PartitionOrDefault()
}

// failoverTargets gives the targets that a failover of the chain uses.
func failoverTargets(chain *structs.CompiledDiscoveryChain) map[string]struct{} {
	excludedTargets := make(map[string]struct{})
	for _, n := range chain.Nodes {
		if n == nil || n.Resolver == nil || n.Resolver.Failover == nil {
			continue
		}
		for _, t := range n.Resolver.Failover.Targets {
			excludedTargets[t] = struct{}{}
		}
	}
	return excludedTargets
}

// convertTargetsToTestSpiffeIDs gives the test SPIFFE ID of each target
// that is not a failover target, with the target ID for error texts. A peer
// target uses the peer name as its datacenter and an other trust domain, so
// it does not clash with a datacenter.
func convertTargetsToTestSpiffeIDs(chain *structs.CompiledDiscoveryChain) map[string]string {
	excludedTargets := failoverTargets(chain)

	out := make(map[string]string)
	for tid, t := range chain.Targets {
		if _, ok := excludedTargets[tid]; ok {
			continue
		}

		testSpiffeID := connect.SpiffeIDService{
			Host:       dummyTrustDomain,
			Partition:  t.Partition,
			Namespace:  t.Namespace,
			Datacenter: t.Datacenter,
			Service:    t.Service,
		}
		if t.Peer != "" {
			testSpiffeID.Datacenter = t.Peer
			testSpiffeID.Host = dummyPeerTrustDomain
		}

		uri := testSpiffeID.URI().String()
		if _, ok := out[uri]; !ok {
			out[uri] = tid
		}
	}
	return out
}
