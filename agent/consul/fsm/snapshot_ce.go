// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package fsm

import (
	"fmt"
	"io"
	"net"

	"github.com/go-viper/mapstructure/v2"
	"github.com/hashicorp/go-memdb"
	"github.com/hashicorp/raft"

	"github.com/hashicorp/go-msgpack/v2/codec"

	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

// restorerTable returns the restorer for each record type of a snapshot. A
// map literal cannot have the same key two times, so each record type has one
// restorer.
func restorerTable() map[structs.MessageType]restorer {
	return map[structs.MessageType]restorer{
		structs.RegisterRequestType:          restoreRegistration,
		structs.KVSRequestType:               restoreKV,
		structs.TombstoneRequestType:         restoreTombstone,
		structs.SessionRequestType:           restoreSession,
		structs.CoordinateBatchUpdateType:    restoreCoordinates,
		structs.PreparedQueryRequestType:     restorePreparedQuery,
		structs.AutopilotRequestType:         restoreAutopilot,
		structs.ConnectCARequestType:         restoreConnectCA,
		structs.ConnectCAProviderStateType:   restoreConnectCAProviderState,
		structs.ConnectCAConfigType:          restoreConnectCAConfig,
		structs.IndexRequestType:             restoreIndex,
		structs.ACLTokenSetRequestType:       restoreToken,
		structs.ACLPolicySetRequestType:      restorePolicy,
		structs.ConfigEntryRequestType:       restoreConfigEntry,
		structs.ACLRoleSetRequestType:        restoreRole,
		structs.ACLBindingRuleSetRequestType: restoreBindingRule,
		structs.ACLAuthMethodSetRequestType:  restoreAuthMethod,
		structs.FederationStateRequestType:   restoreFederationState,
		structs.SystemMetadataRequestType:    restoreSystemMetadata,
		structs.ServiceVirtualIPRequestType:  restoreServiceVirtualIP,
		structs.FreeVirtualIPRequestType:     restoreFreeVirtualIP,
		structs.PeeringWriteType:             restorePeering,
		structs.PeeringTrustBundleWriteType:  restorePeeringTrustBundle,
		structs.PeeringSecretsWriteType:      restorePeeringSecrets,
		structs.NamespaceUpsertRequestType:   restoreNamespace,
		structs.PartitionUpsertRequestType:   restorePartition,
	}
}

// persistCE writes each record type of the CE state store to the sink.
func persistCE(s *snapshot, sink raft.SnapshotSink, encoder *codec.Encoder) error {
	// semscope: allow(NASA-P10-09) the list holds one persist method for each record group.
	persisters := []func(raft.SnapshotSink, *codec.Encoder) error{
		s.persistPartitions,
		s.persistNamespaces,
		s.persistVirtualIPs,
		s.persistNodes,
		s.persistSessions,
		s.persistACLs,
		s.persistKVs,
		s.persistTombstones,
		s.persistPreparedQueries,
		s.persistAutopilot,
		s.persistConnectCA,
		s.persistConnectCAProviderState,
		s.persistConnectCAConfig,
		s.persistConfigEntries,
		s.persistFederationStates,
		s.persistSystemMetadata,
		s.persistIndex,
		s.persistPeerings,
		s.persistPeeringTrustBundles,
		s.persistPeeringSecrets,
	}
	for _, persist := range persisters {
		if err := persist(sink, encoder); err != nil {
			return err
		}
	}
	return nil
}

// writeRecord writes the type byte and the encoded value of one snapshot
// record.
func writeRecord(sink io.Writer, encoder *codec.Encoder, msg structs.MessageType, v interface{}) error {
	if _, err := sink.Write([]byte{byte(msg)}); err != nil {
		return err
	}
	return encoder.Encode(v)
}

// persistIter writes one record of type msg for each value of the iterator.
// Each value must have the type T.
func persistIter[T any](sink io.Writer, encoder *codec.Encoder, msg structs.MessageType, iter memdb.ResultIterator) error {
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		v, ok := raw.(T)
		if !ok {
			return fmt.Errorf("snapshot record type %d: unexpected value type %T", msg, raw)
		}
		if err := writeRecord(sink, encoder, msg, v); err != nil {
			return err
		}
	}
	return nil
}

// persistSlice writes one record of type msg for each value of the slice.
func persistSlice[T any](sink io.Writer, encoder *codec.Encoder, msg structs.MessageType, values []T) error {
	for _, v := range values {
		if err := writeRecord(sink, encoder, msg, v); err != nil {
			return err
		}
	}
	return nil
}

// persistNodes writes a registration for each node, with its services and
// checks, and then the coordinates.
func (s *snapshot) persistNodes(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	nodes, err := s.state.Nodes()
	if err != nil {
		return err
	}
	for raw := nodes.Next(); raw != nil; raw = nodes.Next() {
		n, ok := raw.(*structs.Node)
		if !ok {
			return fmt.Errorf("snapshot nodes: unexpected value type %T", raw)
		}
		err = s.persistNode(sink, encoder, n)
		if err != nil {
			return err
		}
	}

	// Save the coordinates separately, because they are not part of the
	// register request interface. So that we do not copy them, we make
	// batches with a single coordinate each.
	coords, err := s.state.Coordinates()
	if err != nil {
		return err
	}
	for raw := coords.Next(); raw != nil; raw = coords.Next() {
		coord, ok := raw.(*structs.Coordinate)
		if !ok {
			return fmt.Errorf("snapshot coordinates: unexpected value type %T", raw)
		}
		updates := structs.Coordinates{coord}
		if err := writeRecord(sink, encoder, structs.CoordinateBatchUpdateType, &updates); err != nil {
			return err
		}
	}
	return nil
}

// persistNode writes the registration of one node, then one registration for
// each of its services and checks.
func (s *snapshot) persistNode(sink raft.SnapshotSink, encoder *codec.Encoder, n *structs.Node) error {
	nodeEntMeta := n.GetEnterpriseMeta()
	req := n.ToRegisterRequest()
	if err := writeRecord(sink, encoder, structs.RegisterRequestType, &req); err != nil {
		return err
	}

	services, err := s.state.Services(n.Node, nodeEntMeta, n.PeerName)
	if err != nil {
		return err
	}
	for raw := services.Next(); raw != nil; raw = services.Next() {
		svc, ok := raw.(*structs.ServiceNode)
		if !ok {
			return fmt.Errorf("snapshot services: unexpected value type %T", raw)
		}
		req.Service = svc.ToNodeService()
		err = writeRecord(sink, encoder, structs.RegisterRequestType, &req)
		if err != nil {
			return err
		}
	}

	req.Service = nil
	checks, err := s.state.Checks(n.Node, nodeEntMeta, n.PeerName)
	if err != nil {
		return err
	}
	for raw := checks.Next(); raw != nil; raw = checks.Next() {
		check, ok := raw.(*structs.HealthCheck)
		if !ok {
			return fmt.Errorf("snapshot checks: unexpected value type %T", raw)
		}
		req.Check = check
		if err := writeRecord(sink, encoder, structs.RegisterRequestType, &req); err != nil {
			return err
		}
	}
	return nil
}

func (s *snapshot) persistSessions(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	sessions, err := s.state.Sessions()
	if err != nil {
		return err
	}
	return persistIter[*structs.Session](sink, encoder, structs.SessionRequestType, sessions)
}

// persistACLs writes the ACL tokens, policies, roles, binding rules and auth
// methods. It does not examine the expiration times. The deletes are explicit.
func (s *snapshot) persistACLs(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	tokens, err := s.state.ACLTokens()
	if err != nil {
		return err
	}
	err = persistIter[*structs.ACLToken](sink, encoder, structs.ACLTokenSetRequestType, tokens)
	if err != nil {
		return err
	}
	policies, err := s.state.ACLPolicies()
	if err != nil {
		return err
	}
	err = persistIter[*structs.ACLPolicy](sink, encoder, structs.ACLPolicySetRequestType, policies)
	if err != nil {
		return err
	}
	roles, err := s.state.ACLRoles()
	if err != nil {
		return err
	}
	err = persistIter[*structs.ACLRole](sink, encoder, structs.ACLRoleSetRequestType, roles)
	if err != nil {
		return err
	}
	rules, err := s.state.ACLBindingRules()
	if err != nil {
		return err
	}
	err = persistIter[*structs.ACLBindingRule](sink, encoder, structs.ACLBindingRuleSetRequestType, rules)
	if err != nil {
		return err
	}
	methods, err := s.state.ACLAuthMethods()
	if err != nil {
		return err
	}
	return persistIter[*structs.ACLAuthMethod](sink, encoder, structs.ACLAuthMethodSetRequestType, methods)
}

func (s *snapshot) persistKVs(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	entries, err := s.state.KVs()
	if err != nil {
		return err
	}
	return persistIter[*structs.DirEntry](sink, encoder, structs.KVSRequestType, entries)
}

func (s *snapshot) persistTombstones(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	stones, err := s.state.Tombstones()
	if err != nil {
		return err
	}
	for raw := stones.Next(); raw != nil; raw = stones.Next() {
		stone, ok := raw.(*state.Tombstone)
		if !ok {
			return fmt.Errorf("snapshot tombstones: unexpected value type %T", raw)
		}
		// For historical reasons, the snapshots keep these as KV entries.
		// We keep the snapshot format compatible with pre-0.6 versions
		// for now.
		fake := &structs.DirEntry{
			Key: stone.Key,
			RaftIndex: structs.RaftIndex{
				ModifyIndex: stone.Index,
			},
		}
		if err := writeRecord(sink, encoder, structs.TombstoneRequestType, fake); err != nil {
			return err
		}
	}
	return nil
}

func (s *snapshot) persistPreparedQueries(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	queries, err := s.state.PreparedQueries()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.PreparedQueryRequestType, queries)
}

func (s *snapshot) persistAutopilot(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	config, err := s.state.Autopilot()
	if err != nil {
		return err
	}
	// Do not write a nil config to a snapshot.
	if config == nil {
		return nil
	}
	return writeRecord(sink, encoder, structs.AutopilotRequestType, config)
}

func (s *snapshot) persistConnectCA(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	roots, err := s.state.CARoots()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.ConnectCARequestType, roots)
}

func (s *snapshot) persistConnectCAConfig(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	config, err := s.state.CAConfig()
	if err != nil {
		return err
	}
	// Do not write a nil config to a snapshot.
	if config == nil {
		return nil
	}
	return writeRecord(sink, encoder, structs.ConnectCAConfigType, config)
}

func (s *snapshot) persistConnectCAProviderState(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	providerStates, err := s.state.CAProviderState()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.ConnectCAProviderStateType, providerStates)
}

func (s *snapshot) persistConfigEntries(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	entries, err := s.state.ConfigEntries()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// Encode the entry request without an operation, because the restore does not need it.
		// We use the request for its custom decode/encode logic for the ConfigEntry
		// interface.
		req := &structs.ConfigEntryRequest{
			Entry: entry,
		}
		if err := writeRecord(sink, encoder, structs.ConfigEntryRequestType, req); err != nil {
			return err
		}
	}
	return nil
}

func (s *snapshot) persistFederationStates(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	fedStates, err := s.state.FederationStates()
	if err != nil {
		return err
	}
	for _, fedState := range fedStates {
		req := &structs.FederationStateRequest{
			Op:    structs.FederationStateUpsert,
			State: fedState,
		}
		if err := writeRecord(sink, encoder, structs.FederationStateRequestType, req); err != nil {
			return err
		}
	}
	return nil
}

func (s *snapshot) persistSystemMetadata(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	entries, err := s.state.SystemMetadataEntries()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.SystemMetadataRequestType, entries)
}

// persistPartitions writes a record for each partition row (ADR-0025). The
// records come first, so a restore has the partitions before their
// namespaces and their data.
func (s *snapshot) persistPartitions(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	partitions, err := s.state.Partitions()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.PartitionUpsertRequestType, partitions)
}

// persistNamespaces writes a record for each namespace row (ADR-0024). The
// records come first, so a restore has the namespaces before their data.
func (s *snapshot) persistNamespaces(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	namespaces, err := s.state.Namespaces()
	if err != nil {
		return err
	}
	return persistSlice(sink, encoder, structs.NamespaceUpsertRequestType, namespaces)
}

func (s *snapshot) persistIndex(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	iter, err := s.state.Indexes()
	if err != nil {
		return err
	}
	return persistIter[*state.IndexEntry](sink, encoder, structs.IndexRequestType, iter)
}

func (s *snapshot) persistVirtualIPs(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	serviceVIPs, err := s.state.ServiceVirtualIPs()
	if err != nil {
		return err
	}
	err = persistIter[state.ServiceVirtualIP](sink, encoder, structs.ServiceVirtualIPRequestType, serviceVIPs)
	if err != nil {
		return err
	}
	freeVIPs, err := s.state.FreeVirtualIPs()
	if err != nil {
		return err
	}
	return persistIter[state.FreeVirtualIP](sink, encoder, structs.FreeVirtualIPRequestType, freeVIPs)
}

func (s *snapshot) persistPeerings(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	peerings, err := s.state.Peerings()
	if err != nil {
		return err
	}
	return persistIter[*pbpeering.Peering](sink, encoder, structs.PeeringWriteType, peerings)
}

func (s *snapshot) persistPeeringTrustBundles(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	ptbs, err := s.state.PeeringTrustBundles()
	if err != nil {
		return err
	}
	return persistIter[*pbpeering.PeeringTrustBundle](sink, encoder, structs.PeeringTrustBundleWriteType, ptbs)
}

func (s *snapshot) persistPeeringSecrets(sink raft.SnapshotSink, encoder *codec.Encoder) error {
	secrets, err := s.state.PeeringSecrets()
	if err != nil {
		return err
	}
	return persistIter[*pbpeering.PeeringSecrets](sink, encoder, structs.PeeringSecretsWriteType, secrets)
}

func restoreRegistration(header *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.RegisterRequest
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.Registration(header.LastIndex, &req); err != nil {
		return err
	}
	return nil
}

func restoreKV(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.DirEntry
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.KVS(&req); err != nil {
		return err
	}
	return nil
}

func restoreTombstone(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.DirEntry
	if err := decoder.Decode(&req); err != nil {
		return err
	}

	// For historical reasons, the snapshots keep these as KV
	// entries. We keep the snapshot format compatible with
	// pre-0.6 versions for now.
	stone := &state.Tombstone{
		Key:   req.Key,
		Index: req.ModifyIndex,
	}
	if err := restore.Tombstone(stone); err != nil {
		return err
	}
	return nil
}

func restoreSession(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.Session
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.Session(&req); err != nil {
		return err
	}
	return nil
}

func restoreCoordinates(header *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.Coordinates
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.Coordinates(header.LastIndex, req); err != nil {
		return err
	}
	return nil
}

func restorePreparedQuery(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.PreparedQuery
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.PreparedQuery(&req); err != nil {
		return err
	}
	return nil
}

func restoreAutopilot(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.AutopilotConfig
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.Autopilot(&req); err != nil {
		return err
	}
	return nil
}

func restoreConnectCA(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.CARoot
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.CARoot(&req); err != nil {
		return err
	}
	return nil
}

func restoreConnectCAProviderState(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.CAConsulProviderState
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.CAProviderState(&req); err != nil {
		return err
	}
	return nil
}

func restoreConnectCAConfig(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.CAConfiguration
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.CAConfig(&req); err != nil {
		return err
	}
	return nil
}

func restoreIndex(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req state.IndexEntry
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.IndexRestore(&req)
}

func restoreToken(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ACLToken
	if err := decoder.Decode(&req); err != nil {
		return err
	}

	// only set if unset - mitigates a bug where converted legacy tokens could end up without a hash
	req.SetHash(false)

	return restore.ACLToken(&req)
}

func restorePolicy(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ACLPolicy
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.ACLPolicy(&req)
}

func restoreConfigEntry(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ConfigEntryRequest
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.ConfigEntry(req.Entry)
}

func restoreRole(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ACLRole
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.ACLRole(&req)
}

func restoreBindingRule(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ACLBindingRule
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.ACLBindingRule(&req)
}

func restoreAuthMethod(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.ACLAuthMethod
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.ACLAuthMethod(&req)
}

func restoreFederationState(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.FederationStateRequest
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.FederationState(req.State)
}

func restoreSystemMetadata(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req structs.SystemMetadataEntry
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	return restore.SystemMetadataEntry(&req)
}

// restorePartition adds a partition row from a snapshot record.
func restorePartition(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var p structs.Partition
	if err := decoder.Decode(&p); err != nil {
		return err
	}
	return restore.Partition(&p)
}

// restoreNamespace adds a namespace row from a snapshot record.
func restoreNamespace(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var ns structs.Namespace
	if err := decoder.Decode(&ns); err != nil {
		return err
	}
	return restore.Namespace(&ns)
}

func restoreServiceVirtualIP(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	// Consul 1.13.0 made an incompatible change to state.ServiceVirtualIP (2e4cb6f77d2be36b02e9be0b289b24e5b0afb794).
	// To read the older type, we decode to a map. Then we decode that map into
	// structs.PeeredServiceName first, and then into structs.ServiceName.
	var req struct {
		Service map[string]interface{}
		IP      net.IP

		structs.RaftIndex
	}
	if err := decoder.Decode(&req); err != nil {
		return err
	}

	vip := state.ServiceVirtualIP{
		IP:        req.IP,
		RaftIndex: req.RaftIndex,
	}

	// PeeredServiceName is the expected primary key type.
	var psn structs.PeeredServiceName
	if err := mapstructure.Decode(req.Service, &psn); err != nil {
		return fmt.Errorf("cannot decode to structs.PeeredServiceName: %w", err)
	}
	vip.Service = psn

	// If the expected primary key field is empty, it must be the older ServiceName type.
	if vip.Service.ServiceName.Name == "" {
		var sn structs.ServiceName
		if err := mapstructure.Decode(req.Service, &sn); err != nil {
			return fmt.Errorf("cannot decode to structs.ServiceName: %w", err)
		}
		vip.Service = structs.PeeredServiceName{
			ServiceName: sn,
		}
	}

	if err := restore.ServiceVirtualIP(&vip); err != nil {
		return err
	}
	return nil
}

func restoreFreeVirtualIP(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req state.FreeVirtualIP
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.FreeVirtualIP(req); err != nil {
		return err
	}
	return nil
}

func restorePeering(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req pbpeering.Peering
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.Peering(&req); err != nil {
		return err
	}
	return nil
}

func restorePeeringTrustBundle(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req pbpeering.PeeringTrustBundle
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.PeeringTrustBundle(&req); err != nil {
		return err
	}
	return nil
}

func restorePeeringSecrets(_ *SnapshotHeader, restore *state.Restore, decoder *codec.Decoder) error {
	var req pbpeering.PeeringSecrets
	if err := decoder.Decode(&req); err != nil {
		return err
	}
	if err := restore.PeeringSecrets(&req); err != nil {
		return err
	}
	return nil
}
