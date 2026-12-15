// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/go-memdb"
	"google.golang.org/protobuf/proto"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/configentry"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/lib/maps"
	"github.com/infrashift/openmiso/proto/private/pbpeering"
)

const (
	tablePeering             = "peering"
	tablePeeringTrustBundles = "peering-trust-bundles"
	tablePeeringSecrets      = "peering-secrets"
	tablePeeringSecretUUIDs  = "peering-secret-uuids"
)

// PeeringNameInUseText starts the error that PeeringWrite gives when a
// peering with the same name and a different ID exists. The error can cross
// an RPC as text, so the peering service finds it with this text.
const PeeringNameInUseText = "a peering already exists with the name"

// peeringTableSchema returns the schema of the peering table.
func peeringTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePeering,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[string, *pbpeering.Peering]{
					readIndex:  indexFromUUIDString,
					writeIndex: indexIDFromPeering,
				},
			},
			indexName: {
				Name:         indexName,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *pbpeering.Peering, acl.EnterpriseMeta]{
					readIndex:   indexPeeringFromQuery,
					writeIndex:  indexFromPeering,
					prefixIndex: prefixIndexPeering,
				},
			},
			indexDeleted: {
				Name:         indexDeleted,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[BoolQuery, *pbpeering.Peering]{
					readIndex:  indexDeletedFromBoolQuery,
					writeIndex: indexDeletedFromPeering,
				},
			},
		},
	}
}

// peeringTrustBundlesTableSchema returns the schema of the trust bundle
// table.
func peeringTrustBundlesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePeeringTrustBundles,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *pbpeering.PeeringTrustBundle, acl.EnterpriseMeta]{
					// The peering table uses the same index, because the
					// query value is the peer name.
					readIndex:   indexPeeringFromQuery,
					writeIndex:  indexFromPeeringTrustBundle,
					prefixIndex: prefixIndexPeering,
				},
			},
		},
	}
}

// peeringSecretsTableSchema returns the schema of the peering secrets table.
func peeringSecretsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePeeringSecrets,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[string, *pbpeering.PeeringSecrets]{
					readIndex:  indexFromUUIDString,
					writeIndex: indexIDFromPeeringSecret,
				},
			},
		},
	}
}

// peeringSecretUUIDsTableSchema returns the schema of the table that holds
// each secret UUID in use.
func peeringSecretUUIDsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePeeringSecretUUIDs,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[string, string]{
					readIndex:  indexFromUUIDString,
					writeIndex: indexFromUUIDString,
				},
			},
		},
	}
}

// indexIDFromPeeringSecret indexes the secrets by the peer ID.
func indexIDFromPeeringSecret(p *pbpeering.PeeringSecrets) ([]byte, error) {
	if p.PeerID == "" {
		return nil, errMissingValueForIndex
	}
	return indexFromUUIDString(p.PeerID)
}

// indexIDFromPeering indexes a peering by its ID.
func indexIDFromPeering(p *pbpeering.Peering) ([]byte, error) {
	if p.ID == "" {
		return nil, errMissingValueForIndex
	}
	return indexFromUUIDString(p.ID)
}

// indexDeletedFromPeering indexes a peering by its deletion mark.
func indexDeletedFromPeering(p *pbpeering.Peering) ([]byte, error) {
	var b indexBuilder
	b.Bool(!p.IsActive())
	return b.Bytes(), nil
}

// PeeringSecretsRead gives the secrets of the peering, or nil.
//
// TODO(peering): give the table index, so that the caller can watch for a
// change when the secrets do not exist.
func (s *Store) PeeringSecretsRead(ws memdb.WatchSet, peerID string) (*pbpeering.PeeringSecrets, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringSecretsReadByPeerIDTxn(tx, ws, peerID)
}

// peeringSecretsReadByPeerIDTxn gives the secrets of the peering, or nil.
func peeringSecretsReadByPeerIDTxn(tx ReadTxn, ws memdb.WatchSet, id string) (*pbpeering.PeeringSecrets, error) {
	watchCh, secretRaw, err := tx.FirstWatch(tablePeeringSecrets, indexID, id)
	if err != nil {
		return nil, fmt.Errorf("failed peering secret lookup: %w", err)
	}
	ws.Add(watchCh)

	if secretRaw == nil {
		return nil, nil
	}
	return asType[*pbpeering.PeeringSecrets](secretRaw), nil
}

// PeeringSecretsWrite writes the secrets of a peering.
func (s *Store) PeeringSecretsWrite(idx uint64, req *pbpeering.SecretsWriteRequest) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := peeringSecretsWriteTxn(tx, req); err != nil {
		return fmt.Errorf("failed to write peering secret: %w", err)
	}
	return tx.Commit()
}

// peeringSecretsWriteTxn writes the secrets of a peering. The peering must
// exist.
func peeringSecretsWriteTxn(tx WriteTxn, req *pbpeering.SecretsWriteRequest) error {
	if req == nil || req.Request == nil {
		return nil
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("invalid secret write request: %w", err)
	}

	peering, err := peeringReadByIDTxn(tx, nil, req.PeerID)
	if err != nil {
		return fmt.Errorf("failed to read peering by id: %w", err)
	}
	if peering == nil {
		return fmt.Errorf("unknown peering %q for secret", req.PeerID)
	}

	// The secrets of a dialing peer come from a peering token, and the other
	// cluster made them. This cluster does not examine them.
	if peering.ShouldDial() {
		return writeDialerSecretsTxn(tx, req)
	}

	if stepErr := reserveSecretIDTxn(tx, req); stepErr != nil {
		return stepErr
	}

	existing, err := peeringSecretsReadByPeerIDTxn(tx, nil, req.PeerID)
	if err != nil {
		return err
	}
	secrets, toDelete, err := nextPeeringSecrets(req, existing)
	if err != nil {
		return err
	}
	for _, id := range toDelete {
		if stepErr := tx.Delete(tablePeeringSecretUUIDs, id); stepErr != nil {
			return fmt.Errorf("failed to free UUID: %w", stepErr)
		}
	}

	if stepErr := tx.Insert(tablePeeringSecrets, secrets); stepErr != nil {
		return fmt.Errorf("failed inserting peering: %w", stepErr)
	}
	return nil
}

// writeDialerSecretsTxn writes the active stream secret of a dialing peer.
func writeDialerSecretsTxn(tx WriteTxn, req *pbpeering.SecretsWriteRequest) error {
	r, ok := req.Request.(*pbpeering.SecretsWriteRequest_Establish)
	if !ok {
		return fmt.Errorf("invalid request type %T when persisting stream secret for dialing peer", req.Request)
	}

	secrets := pbpeering.PeeringSecrets{
		PeerID: req.PeerID,
		Stream: &pbpeering.PeeringSecrets_Stream{
			ActiveSecretID: r.Establish.ActiveStreamSecret,
		},
	}
	if err := tx.Insert(tablePeeringSecrets, &secrets); err != nil {
		return fmt.Errorf("failed inserting peering: %w", err)
	}
	return nil
}

// reserveSecretIDTxn records the new secret UUID of the request. It gives an
// error when the UUID is already in use. The RPC handlers examine the UUID
// first, but only this write in the state store makes sure that it is
// unique.
func reserveSecretIDTxn(tx WriteTxn, req *pbpeering.SecretsWriteRequest) error {
	var newSecretID string
	switch r := req.Request.(type) {
	case *pbpeering.SecretsWriteRequest_GenerateToken:
		// A new peering token has only an establishment secret.
		newSecretID = r.GenerateToken.EstablishmentSecret
	case *pbpeering.SecretsWriteRequest_ExchangeSecret:
		// The exchange makes a new pending stream secret. The active
		// stream secret comes only from a pending secret, so the
		// function does not examine it.
		newSecretID = r.ExchangeSecret.PendingStreamSecret
	default:
	}
	if newSecretID == "" {
		return nil
	}

	valid, err := validateProposedPeeringSecretUUIDTxn(tx, newSecretID)
	if err != nil {
		return fmt.Errorf("failed to check peering secret ID: %w", err)
	}
	if !valid {
		return errors.New("peering secret is already in use, retry the operation")
	}
	if stepErr := tx.Insert(tablePeeringSecretUUIDs, newSecretID); stepErr != nil {
		return fmt.Errorf("failed to write secret UUID: %w", stepErr)
	}
	return nil
}

// nextPeeringSecrets gives the secrets after the request, and the secret
// UUIDs that the request replaces.
func nextPeeringSecrets(
	req *pbpeering.SecretsWriteRequest,
	existing *pbpeering.PeeringSecrets,
) (*pbpeering.PeeringSecrets, []string, error) {
	secrets := &pbpeering.PeeringSecrets{PeerID: req.PeerID}
	var (
		toDelete []string
		err      error
	)
	switch r := req.Request.(type) {
	case *pbpeering.SecretsWriteRequest_GenerateToken:
		toDelete = secretsAfterGenerateToken(secrets, r, existing)
	case *pbpeering.SecretsWriteRequest_ExchangeSecret:
		toDelete, err = secretsAfterExchange(secrets, r, existing)
	case *pbpeering.SecretsWriteRequest_PromotePending:
		toDelete, err = secretsAfterPromotePending(secrets, r, existing)
	case *pbpeering.SecretsWriteRequest_Establish:
		// Only a dialing peer calls Establish, and peeringSecretsWriteTxn
		// wrote its secrets before.
		err = errors.New("an accepting peer should not have called Establish RPC")
	default:
		err = fmt.Errorf("got unexpected request type: %T", req.Request)
	}
	if err != nil {
		return nil, nil, err
	}
	return secrets, toDelete, nil
}

// secretsAfterGenerateToken sets the new establishment secret. The stream
// secrets stay, so a new peering token does not stop a stream. The function
// gives the replaced establishment secret.
func secretsAfterGenerateToken(
	secrets *pbpeering.PeeringSecrets,
	r *pbpeering.SecretsWriteRequest_GenerateToken,
	existing *pbpeering.PeeringSecrets,
) []string {
	secrets.Establishment = &pbpeering.PeeringSecrets_Establishment{
		SecretID: r.GenerateToken.GetEstablishmentSecret(),
	}
	secrets.Stream = existing.GetStream()

	if old := existing.GetEstablishment().GetSecretID(); old != "" {
		return []string{old}
	}
	return nil
}

// secretsAfterExchange replaces the establishment secret with a new pending
// stream secret. The active stream secret stays. The function gives the
// replaced establishment and pending secrets.
func secretsAfterExchange(
	secrets *pbpeering.PeeringSecrets,
	r *pbpeering.SecretsWriteRequest_ExchangeSecret,
	existing *pbpeering.PeeringSecrets,
) ([]string, error) {
	if existing == nil {
		return nil, errors.New("cannot exchange peering secret: no known secrets for peering")
	}

	establishment := existing.GetEstablishment().GetSecretID()
	switch establishment {
	case "":
		// An earlier exchange removed the establishment secret. Stop, or
		// this exchange replaces the pending secret of that exchange.
		return nil, errors.New("invalid establishment secret: peering was already established")
	case r.ExchangeSecret.GetEstablishmentSecret():
	default:
		// The request has an old establishment secret: a newer one exists.
		return nil, errors.New("invalid establishment secret")
	}

	secrets.Stream = &pbpeering.PeeringSecrets_Stream{
		PendingSecretID: r.ExchangeSecret.GetPendingStreamSecret(),
		ActiveSecretID:  existing.GetStream().GetActiveSecretID(),
	}

	toDelete := []string{establishment}
	if pending := existing.GetStream().GetPendingSecretID(); pending != "" {
		toDelete = append(toDelete, pending)
	}
	return toDelete, nil
}

// secretsAfterPromotePending makes the pending stream secret the active
// secret. The establishment secret stays. The function gives the replaced
// active secret.
func secretsAfterPromotePending(
	secrets *pbpeering.PeeringSecrets,
	r *pbpeering.SecretsWriteRequest_PromotePending,
	existing *pbpeering.PeeringSecrets,
) ([]string, error) {
	if existing == nil {
		return nil, errors.New("cannot promote pending secret: no known secrets for peering")
	}
	if existing.GetStream().GetPendingSecretID() != r.PromotePending.GetActiveStreamSecret() {
		// More than one dialing cluster can send an Open request with a
		// valid pending secret at the same time. The RPC layer can accept
		// each, but the first request changes the pending secret.
		return nil, errors.New("invalid pending stream secret")
	}

	secrets.Stream = &pbpeering.PeeringSecrets_Stream{
		PendingSecretID: "",
		ActiveSecretID:  r.PromotePending.GetActiveStreamSecret(),
	}
	secrets.Establishment = existing.GetEstablishment()

	if active := existing.GetStream().GetActiveSecretID(); active != "" {
		return []string{active}, nil
	}
	return nil, nil
}

// PeeringSecretsDelete deletes the secrets of a peering.
func (s *Store) PeeringSecretsDelete(idx uint64, peerID string, dialer bool) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := peeringSecretsDeleteTxn(tx, peerID, dialer); err != nil {
		return fmt.Errorf("failed to write peering secret: %w", err)
	}
	return tx.Commit()
}

// peeringSecretsDeleteTxn deletes the secrets of a peering and frees their
// UUIDs. A dialing peer does not record its UUIDs.
func peeringSecretsDeleteTxn(tx WriteTxn, peerID string, dialer bool) error {
	secretRaw, err := tx.First(tablePeeringSecrets, indexID, peerID)
	if err != nil {
		return fmt.Errorf("failed to fetch secret for peering: %w", err)
	}
	if secretRaw == nil {
		return nil
	}
	if stepErr := tx.Delete(tablePeeringSecrets, secretRaw); stepErr != nil {
		return fmt.Errorf("failed to delete secret for peering: %w", stepErr)
	}
	if dialer {
		return nil
	}

	for _, id := range secretUUIDs(asType[*pbpeering.PeeringSecrets](secretRaw)) {
		if stepErr := tx.Delete(tablePeeringSecretUUIDs, id); stepErr != nil {
			return fmt.Errorf("failed to free UUID: %w", stepErr)
		}
	}
	return nil
}

// secretUUIDs gives the secret UUIDs that the secrets use.
func secretUUIDs(secrets *pbpeering.PeeringSecrets) []string {
	var ids []string
	if establishment := secrets.GetEstablishment().GetSecretID(); establishment != "" {
		ids = append(ids, establishment)
	}
	if pending := secrets.GetStream().GetPendingSecretID(); pending != "" {
		ids = append(ids, pending)
	}
	if active := secrets.GetStream().GetActiveSecretID(); active != "" {
		ids = append(ids, active)
	}
	return ids
}

// ValidateProposedPeeringSecretUUID tells if a peering secret can use the
// UUID.
func (s *Store) ValidateProposedPeeringSecretUUID(id string) (bool, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return validateProposedPeeringSecretUUIDTxn(tx, id)
}

// validateProposedPeeringSecretUUIDTxn gives true when no peering secret
// uses the UUID.
func validateProposedPeeringSecretUUIDTxn(tx ReadTxn, secretID string) (bool, error) {
	secretRaw, err := tx.First(tablePeeringSecretUUIDs, indexID, secretID)
	if err != nil {
		return false, fmt.Errorf("failed peering secret lookup: %w", err)
	}
	return secretRaw == nil, nil
}

// PeeringReadByID gives the peering with the ID. When there is no peering,
// it gives the table index, so that the caller can watch for a change.
func (s *Store) PeeringReadByID(ws memdb.WatchSet, id string) (uint64, *pbpeering.Peering, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	peering, err := peeringReadByIDTxn(tx, ws, id)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read peering by id: %w", err)
	}
	if peering == nil {
		return maxIndexWatchTxn(tx, ws, tablePeering), nil, nil
	}
	return peering.ModifyIndex, peering, nil
}

// peeringReadByIDTxn gives the peering with the ID, or nil.
func peeringReadByIDTxn(tx ReadTxn, ws memdb.WatchSet, id string) (*pbpeering.Peering, error) {
	watchCh, peeringRaw, err := tx.FirstWatch(tablePeering, indexID, id)
	if err != nil {
		return nil, fmt.Errorf("failed peering lookup: %w", err)
	}
	ws.Add(watchCh)

	if peeringRaw == nil {
		return nil, nil
	}
	return asType[*pbpeering.Peering](peeringRaw), nil
}

// PeeringRead gives the peering with the name in the query.
func (s *Store) PeeringRead(ws memdb.WatchSet, q Query) (uint64, *pbpeering.Peering, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringReadTxn(tx, ws, q)
}

// peeringReadTxn gives the peering with the name in the query. When there is
// no peering, it gives the table index, so that the caller can watch for a
// change.
func peeringReadTxn(tx ReadTxn, ws memdb.WatchSet, q Query) (uint64, *pbpeering.Peering, error) {
	watchCh, peeringRaw, err := tx.FirstWatch(tablePeering, indexName, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed peering lookup: %w", err)
	}
	ws.Add(watchCh)

	if peeringRaw == nil {
		return maxIndexWatchTxn(tx, ws, partitionedIndexEntryName(tablePeering, q.PartitionOrDefault())), nil, nil
	}
	peering := asType[*pbpeering.Peering](peeringRaw)
	return peering.ModifyIndex, peering, nil
}

// PeeringList gives the peerings in the partition of entMeta, or in all
// partitions for the wildcard.
func (s *Store) PeeringList(ws memdb.WatchSet, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.Peering, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()
	return peeringListTxn(ws, tx, entMeta)
}

// peeringListTxn is PeeringList in tx.
func peeringListTxn(ws memdb.WatchSet, tx ReadTxn, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.Peering, error) {
	var (
		iter memdb.ResultIterator
		err  error
		idx  uint64
	)
	if entMeta.PartitionOrDefault() == structs.WildcardSpecifier {
		iter, err = tx.Get(tablePeering, indexID)
		idx = maxIndexWatchTxn(tx, ws, tablePeering)
	} else {
		iter, err = tx.Get(tablePeering, indexName+"_prefix", entMeta)
		idx = maxIndexWatchTxn(tx, ws, partitionedIndexEntryName(tablePeering, entMeta.PartitionOrDefault()))
	}
	if err != nil {
		return 0, nil, fmt.Errorf("failed peering lookup: %w", err)
	}

	var result []*pbpeering.Peering
	for entry := iter.Next(); entry != nil; entry = iter.Next() {
		result = append(result, asType[*pbpeering.Peering](entry))
	}
	return idx, result, nil
}

// clonePeering gives a deep copy of the peering.
func clonePeering(p *pbpeering.Peering) *pbpeering.Peering {
	clone, ok := proto.Clone(p).(*pbpeering.Peering)
	assert.That(ok, "a clone of a peering must be a peering")
	return clone
}

// PeeringWrite writes a peering and the secrets in the request.
func (s *Store) PeeringWrite(idx uint64, req *pbpeering.PeeringWriteRequest) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	// A Raft entry without a peering must not stop the server.
	p := req.GetPeering()
	if p == nil {
		return errors.New("missing peering")
	}
	if err := validatePeeringWrite(p); err != nil {
		return err
	}

	done, err := preparePeeringWriteTxn(tx, idx, p)
	if err != nil || done {
		return err
	}

	// Delete the secrets when the peering has a deletion mark or has ended.
	if !p.IsActive() {
		if stepErr := peeringSecretsDeleteTxn(tx, p.ID, p.ShouldDial()); stepErr != nil {
			return fmt.Errorf("failed to delete peering secrets: %w", stepErr)
		}
	}

	// Write the peering before its secrets, because the secrets need the
	// peering.
	if stepErr := tx.Insert(tablePeering, p); stepErr != nil {
		return fmt.Errorf("failed inserting peering: %w", stepErr)
	}
	if stepErr := peeringSecretsWriteTxn(tx, req.GetSecretsRequest()); stepErr != nil {
		return fmt.Errorf("failed to write peering establishment secret: %w", stepErr)
	}
	if stepErr := updatePeeringTableIndexes(tx, idx, p.PartitionOrDefault()); stepErr != nil {
		return stepErr
	}
	return tx.Commit()
}

// validatePeeringWrite examines the fields of a peering to write.
func validatePeeringWrite(p *pbpeering.Peering) error {
	if p.ID == "" {
		return errors.New("missing peering ID")
	}
	if p.Name == "" {
		return errors.New("missing peering name")
	}
	hasDeletedAt := p.DeletedAt != nil && !structs.IsZeroProtoTime(p.DeletedAt)
	if p.State == pbpeering.PeeringState_DELETING && !hasDeletedAt {
		return errors.New("missing deletion time for peering in deleting state")
	}
	if hasDeletedAt && p.State != pbpeering.PeeringState_DELETING {
		return fmt.Errorf("unexpected state for peering with deletion time: %s", pbpeering.PeeringStateToAPI(p.State))
	}
	return nil
}

// preparePeeringWriteTxn sets the indexes and the defaults of p from the
// peering with the same name. It gives true when the write must not change
// the state store.
func preparePeeringWriteTxn(tx WriteTxn, idx uint64, p *pbpeering.Peering) (bool, error) {
	_, existing, err := peeringReadTxn(tx, nil, Query{
		Value:          p.Name,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(p.Partition),
	})
	if err != nil {
		return false, err
	}
	if existing != nil {
		return mergeExistingPeering(idx, existing, p)
	}
	return false, prepareNewPeeringTxn(tx, idx, p)
}

// mergeExistingPeering sets the fields of p from the stored peering with the
// same name. It gives true when the write must not change the state
// store.
func mergeExistingPeering(idx uint64, existing, p *pbpeering.Peering) (bool, error) {
	if p.ShouldDial() != existing.ShouldDial() {
		return false, fmt.Errorf("cannot switch peering dialing mode from %t to %t", existing.ShouldDial(), p.ShouldDial())
	}
	if p.ID != existing.ID {
		return false, fmt.Errorf("%s %q and a different ID %q", PeeringNameInUseText, p.Name, existing.ID)
	}

	switch {
	case existing.State == pbpeering.PeeringState_DELETING && p.State == pbpeering.PeeringState_TERMINATED:
		// The peer ends a peering that is already marked for deletion.
		return true, nil
	case existing.State == pbpeering.PeeringState_DELETING && p.State == pbpeering.PeeringState_DELETING:
		return true, nil
	case existing.State == pbpeering.PeeringState_TERMINATED && p.State == pbpeering.PeeringState_TERMINATED:
		return true, nil
	case existing.State == pbpeering.PeeringState_DELETING:
		// Do not change a peering that has a deletion mark. This stops
		// new peering tokens until the deletion is complete.
		return false, errors.New("cannot write to peering that is marked for deletion")
	default:
	}

	if p.State == pbpeering.PeeringState_UNDEFINED {
		p.State = existing.State
	}
	// Do not replace the remote information with empty data.
	if !existing.Remote.IsEmpty() && p.Remote.IsEmpty() {
		p.Remote = &pbpeering.RemoteInfo{
			Partition:  existing.Remote.Partition,
			Datacenter: existing.Remote.Datacenter,
			Locality:   existing.Remote.Locality,
		}
	}
	p.StreamStatus = nil
	p.CreateIndex = existing.CreateIndex
	p.ModifyIndex = idx
	return false, nil
}

// prepareNewPeeringTxn sets the fields of a new peering.
func prepareNewPeeringTxn(tx WriteTxn, idx uint64, p *pbpeering.Peering) error {
	idMatch, err := peeringReadByIDTxn(tx, nil, p.ID)
	if err != nil {
		return err
	}
	if idMatch != nil {
		return fmt.Errorf("a peering already exists with the ID %q and a different name %q", p.ID, idMatch.Name)
	}
	if !p.IsActive() {
		return errors.New("cannot create a new peering marked for deletion")
	}
	if err := partitionWriteCheckTxn(tx, p.Partition); err != nil {
		return err
	}
	if p.State == pbpeering.PeeringState_UNDEFINED {
		p.State = pbpeering.PeeringState_PENDING
	}
	p.CreateIndex = idx
	p.ModifyIndex = idx
	return nil
}

// PeeringDelete deletes the peering with the name in the query. The peering
// must have a deletion mark first.
func (s *Store) PeeringDelete(idx uint64, q Query) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := tx.First(tablePeering, indexName, q)
	if err != nil {
		return fmt.Errorf("failed peering lookup: %w", err)
	}
	if existing == nil {
		return nil
	}
	if asType[*pbpeering.Peering](existing).IsActive() {
		return errors.New("cannot delete a peering without first marking for deletion")
	}

	if stepErr := tx.Delete(tablePeering, existing); stepErr != nil {
		return fmt.Errorf("failed deleting peering: %w", stepErr)
	}
	if stepErr := updatePeeringTableIndexes(tx, idx, q.PartitionOrDefault()); stepErr != nil {
		return stepErr
	}
	return tx.Commit()
}

// PeeringTerminateByID marks the peering with the ID as ended.
func (s *Store) PeeringTerminateByID(idx uint64, id string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := peeringReadByIDTxn(tx, nil, id)
	if err != nil {
		return fmt.Errorf("failed to read peering %q: %w", id, err)
	}
	if existing == nil {
		return nil
	}

	clone := clonePeering(existing)
	clone.State = pbpeering.PeeringState_TERMINATED
	clone.ModifyIndex = idx

	if stepErr := tx.Insert(tablePeering, clone); stepErr != nil {
		return fmt.Errorf("failed inserting peering: %w", stepErr)
	}
	if stepErr := updatePeeringTableIndexes(tx, idx, clone.PartitionOrDefault()); stepErr != nil {
		return stepErr
	}
	return tx.Commit()
}

// ExportedServicesForPeer gives the typical and the proxy services that the
// partition exports to a peer.
//
// TODO(peering): think about terminating gateways. A terminating gateway can
// be the correct destination for an upstream mesh service. The config entry
// of the gateway has that data, and peers do not get it. Peers that do not
// connect through a remote mesh gateway do not know to use the terminating
// gateway.
func (s *Store) ExportedServicesForPeer(ws memdb.WatchSet, peerID, dc string) (uint64, *structs.ExportedServiceList, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	peering, err := peeringReadByIDTxn(tx, ws, peerID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read peering: %w", err)
	}
	if peering == nil {
		return 0, &structs.ExportedServiceList{}, nil
	}

	return exportedServicesForPeerTxn(ws, tx, peering, dc)
}

// ExportedServicesForAllPeersByName gives, for each peer name, the sorted
// discovery chains that the partition exports to that peer.
func (s *Store) ExportedServicesForAllPeersByName(ws memdb.WatchSet, dc string, entMeta acl.EnterpriseMeta) (
	maxIdx uint64, out map[string]structs.ServiceList, err error,
) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	maxIdx, peerings, err := peeringListTxn(ws, tx, entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to list peerings: %w", err)
	}

	out = make(map[string]structs.ServiceList)
	for _, peering := range peerings {
		idx, list, listErr := exportedServicesForPeerTxn(ws, tx, peering, dc)
		if listErr != nil {
			return 0, nil, fmt.Errorf("failed to list exported services for peer %q: %w", peering.ID, listErr)
		}
		maxIdx = max(maxIdx, idx)
		m := list.ListAllDiscoveryChains()
		if len(m) > 0 {
			sns := maps.SliceOfKeys(m)
			sort.Sort(structs.ServiceList(sns))
			out[peering.Name] = sns
		}
	}
	return maxIdx, out, nil
}

// peerExports collects the services that a partition exports to one peer.
type peerExports struct {
	tx     ReadTxn
	ws     memdb.WatchSet
	maxIdx uint64

	// services holds each exported service name. The function finds the
	// connect data and the discovery chain data of these names.
	services map[structs.ServiceName]struct{}

	// connectServices holds each exported connect service name.
	connectServices map[structs.ServiceName]struct{}

	// namespaceConnectServices holds the connect service names of each
	// partition and namespace pair.
	namespaceConnectServices map[acl.EnterpriseMeta]map[string]struct{}

	// namespaceDiscoChains holds the discovery chain names of each
	// partition and namespace pair.
	namespaceDiscoChains map[acl.EnterpriseMeta]map[string]struct{}

	// chainInfo holds the protocol and the targets of each connect service.
	chainInfo map[structs.ServiceName]structs.ExportedDiscoveryChainInfo
}

// newPeerExports returns an empty collector for tx.
func newPeerExports(tx ReadTxn, ws memdb.WatchSet, maxIdx uint64) *peerExports {
	return &peerExports{
		tx:                       tx,
		ws:                       ws,
		maxIdx:                   maxIdx,
		services:                 make(map[structs.ServiceName]struct{}),
		connectServices:          make(map[structs.ServiceName]struct{}),
		namespaceConnectServices: make(map[acl.EnterpriseMeta]map[string]struct{}),
		namespaceDiscoChains:     make(map[acl.EnterpriseMeta]map[string]struct{}),
		chainInfo:                make(map[structs.ServiceName]structs.ExportedDiscoveryChainInfo),
	}
}

// insertName adds name to the set of entMeta in m.
func insertName(m map[acl.EnterpriseMeta]map[string]struct{}, entMeta acl.EnterpriseMeta, name string) {
	names, ok := m[entMeta]
	if !ok {
		names = make(map[string]struct{})
		m[entMeta] = names
	}
	names[name] = struct{}{}
}

// exportedToPeer tells if the export has a consumer with the peer name.
func exportedToPeer(svc *structs.ExportedService, peerName string) bool {
	for _, consumer := range svc.Consumers {
		if consumer.Peer == peerName {
			return true
		}
	}
	return false
}

// exportedServicesForPeerTxn gives the services that the partition of the
// peering exports to the peer. It also gives the discovery chain targets of
// these services. The datacenter is necessary to compile discovery chains.
func exportedServicesForPeerTxn(
	ws memdb.WatchSet,
	tx ReadTxn,
	peering *pbpeering.Peering,
	dc string,
) (uint64, *structs.ExportedServiceList, error) {
	if dc == "" {
		return 0, nil, errors.New("datacenter cannot be empty")
	}

	entMeta := structs.NodeEnterpriseMetaInPartition(peering.Partition)
	idx, exportConf, err := getSimplifiedExportedServices(tx, ws, nil, *entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to fetch simplified exported-services config entry: %w", err)
	}
	maxIdx := max(peering.ModifyIndex, idx)
	if exportConf == nil {
		return maxIdx, &structs.ExportedServiceList{}, nil
	}

	e := newPeerExports(tx, ws, maxIdx)
	if stepErr := e.addExports(exportConf, peering.Name, entMeta.PartitionOrDefault()); stepErr != nil {
		return 0, nil, stepErr
	}
	if stepErr := e.findConnectServices(); stepErr != nil {
		return 0, nil, stepErr
	}
	if stepErr := e.findChainInfo(dc); stepErr != nil {
		return 0, nil, stepErr
	}

	sortedServices := maps.SliceOfKeys(e.services)
	structs.ServiceList(sortedServices).Sort()
	list := &structs.ExportedServiceList{
		Services:    sortedServices,
		DiscoChains: e.chainInfo,
	}
	return e.maxIdx, list, nil
}

// addExports adds the services that the config entry exports to the peer.
// It does not add the "consul" service, and it expands each wildcard.
func (e *peerExports) addExports(exportConf *SimplifiedExportedServices, peerName, partition string) error {
	for i := range exportConf.Services {
		svc := &exportConf.Services[i]
		if svc.Name == structs.ConsulServiceName || !exportedToPeer(svc, peerName) {
			continue
		}
		svcEntMeta := acl.NewEnterpriseMetaWithPartition(partition, svc.Namespace)
		if svc.Name != structs.WildcardSpecifier {
			e.services[structs.NewServiceName(svc.Name, &svcEntMeta)] = struct{}{}
			continue
		}
		if err := e.addWildcardExports(svcEntMeta); err != nil {
			return err
		}
	}
	return nil
}

// addWildcardExports adds each typical service and each discovery chain of
// the namespace. The discovery chains are connect services.
func (e *peerExports) addWildcardExports(svcEntMeta acl.EnterpriseMeta) error {
	idx, typicalServices, err := serviceNamesOfKindTxn(e.tx, e.ws, structs.ServiceKindTypical, svcEntMeta)
	if err != nil {
		return fmt.Errorf("failed to get typical service names: %w", err)
	}
	e.maxIdx = max(e.maxIdx, idx)
	for _, sn := range typicalServices {
		if sn.Service.Name != structs.ConsulServiceName {
			e.services[sn.Service] = struct{}{}
		}
	}

	// A service-resolver, service-router or service-splitter config entry
	// makes a connect service.
	idx, discoChains, err := listDiscoveryChainNamesTxn(e.tx, e.ws, nil, svcEntMeta)
	if err != nil {
		return fmt.Errorf("failed to get discovery chain names: %w", err)
	}
	e.maxIdx = max(e.maxIdx, idx)
	for _, sn := range discoChains {
		if sn.Name != structs.ConsulServiceName {
			e.connectServices[sn] = struct{}{}
			insertName(e.namespaceDiscoChains, svcEntMeta, sn.Name)
		}
	}
	return nil
}

// findConnectServices finds the exported services that are connect
// services.
func (e *peerExports) findConnectServices() error {
	for sn := range e.services {
		if _, ok := e.connectServices[sn]; ok {
			continue
		}
		if err := e.addIfConnectService(sn); err != nil {
			return err
		}
	}
	return nil
}

// addIfConnectService adds sn to the connect services when one of these is
// true:
//   - a discovery chain config entry has its name
//   - it has a sidecar of kind connect-proxy, or it is connect native
//   - a terminating gateway has it
//
// The function examines each of them, because each adds a watch.
func (e *peerExports) addIfConnectService(sn structs.ServiceName) error {
	if err := e.loadDiscoChains(sn.EnterpriseMeta); err != nil {
		return err
	}
	if _, ok := e.namespaceDiscoChains[sn.EnterpriseMeta][sn.Name]; ok {
		e.connectServices[sn] = struct{}{}
	}

	if err := e.loadConnectServices(sn.EnterpriseMeta); err != nil {
		return err
	}
	if _, ok := e.namespaceConnectServices[sn.EnterpriseMeta][sn.Name]; ok {
		e.connectServices[sn] = struct{}{}
	}

	viaGateway, err := e.hasTerminatingGateway(sn)
	if err != nil {
		return err
	}
	if viaGateway {
		e.connectServices[sn] = struct{}{}
	}
	return nil
}

// loadDiscoChains reads the discovery chain names of the namespace once.
func (e *peerExports) loadDiscoChains(entMeta acl.EnterpriseMeta) error {
	if _, ok := e.namespaceDiscoChains[entMeta]; ok {
		return nil
	}
	idx, chains, err := listDiscoveryChainNamesTxn(e.tx, e.ws, nil, entMeta)
	if err != nil {
		return fmt.Errorf("failed to get connect services: %w", err)
	}
	e.maxIdx = max(e.maxIdx, idx)
	for _, sn := range chains {
		insertName(e.namespaceDiscoChains, sn.EnterpriseMeta, sn.Name)
	}
	return nil
}

// loadConnectServices reads the connect service names of the namespace
// once. The service names table is faster than the service instance table.
func (e *peerExports) loadConnectServices(entMeta acl.EnterpriseMeta) error {
	if _, ok := e.namespaceConnectServices[entMeta]; ok {
		return nil
	}
	idx, connectServices, err := serviceNamesOfKindTxn(e.tx, e.ws, structs.ServiceKindConnectEnabled, entMeta)
	if err != nil {
		return fmt.Errorf("failed to get connect services: %w", err)
	}
	e.maxIdx = max(e.maxIdx, idx)
	for _, ksn := range connectServices {
		insertName(e.namespaceConnectServices, entMeta, ksn.Service.Name)
	}
	return nil
}

// hasTerminatingGateway tells if a terminating gateway has the service.
func (e *peerExports) hasTerminatingGateway(sn structs.ServiceName) (bool, error) {
	svcGateways, err := e.tx.Get(tableGatewayServices, indexService, sn)
	if err != nil {
		return false, fmt.Errorf("failed gateway lookup for %q: %w", sn.Name, err)
	}
	e.ws.Add(svcGateways.WatchCh())
	for raw := svcGateways.Next(); raw != nil; raw = svcGateways.Next() {
		if asType[*structs.GatewayService](raw).GatewayKind == structs.ServiceKindTerminatingGateway {
			return true, nil
		}
	}
	return false, nil
}

// findChainInfo finds the protocol and the targets of each connect service.
func (e *peerExports) findChainInfo(dc string) error {
	for svc := range e.connectServices {
		if err := e.addChainInfo(dc, svc); err != nil {
			return err
		}
	}
	return nil
}

// addChainInfo adds the protocol and the targets of svc. A chain with a
// target in the "consul" service is not exported. Only L4 protocols need
// the targets, because mesh gateways do not intercept them.
func (e *peerExports) addChainInfo(dc string, svc structs.ServiceName) error {
	idx, protocol, err := protocolForService(e.tx, e.ws, svc)
	if err != nil {
		return fmt.Errorf("failed to get protocol for service %q: %w", svc, err)
	}
	e.maxIdx = max(e.maxIdx, idx)

	idx, targets, err := discoveryChainOriginalTargetsTxn(e.tx, e.ws, dc, svc.Name, &svc.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("failed to get discovery chain targets for service %q: %w", svc, err)
	}
	e.maxIdx = max(e.maxIdx, idx)

	for _, t := range targets {
		if t.Service == structs.ConsulServiceName {
			return nil
		}
	}

	info := structs.ExportedDiscoveryChainInfo{Protocol: protocol}
	if !structs.IsProtocolHTTPLike(protocol) {
		sort.Slice(targets, func(i, j int) bool {
			return targets[i].ID < targets[j].ID
		})
		info.TCPTargets = targets
	}
	e.chainInfo[svc] = info
	return nil
}

// listAllExportedServices gives the set of services that the partition
// exports to a peer.
func listAllExportedServices(
	ws memdb.WatchSet,
	tx ReadTxn,
	overrides map[configentry.KindName]structs.ConfigEntry,
	entMeta acl.EnterpriseMeta,
) (map[structs.ServiceName]struct{}, error) {
	services, err := listServicesExportedToAnyPeerByConfigEntry(ws, tx, entMeta, overrides)
	if err != nil {
		return nil, err
	}
	found := make(map[structs.ServiceName]struct{}, len(services))
	for _, svc := range services {
		found[svc] = struct{}{}
	}
	return found, nil
}

// listServicesExportedToAnyPeerByConfigEntry gives the sorted services that
// the partition exports to at least one peer. The overrides replace config
// entries of the state store.
func listServicesExportedToAnyPeerByConfigEntry(
	ws memdb.WatchSet,
	tx ReadTxn,
	entMeta acl.EnterpriseMeta,
	overrides map[configentry.KindName]structs.ConfigEntry,
) ([]structs.ServiceName, error) {
	_, exports, err := getSimplifiedExportedServices(tx, ws, overrides, entMeta)
	if err != nil {
		return nil, err
	}
	if exports == nil {
		return nil, nil
	}

	found := make(map[structs.ServiceName]struct{})
	for i := range exports.Services {
		svc := &exports.Services[i]
		if !exportedToAnyPeer(svc) {
			continue
		}
		svcMeta := acl.NewEnterpriseMetaWithPartition(entMeta.PartitionOrDefault(), svc.Namespace)
		if svc.Name != structs.WildcardSpecifier {
			found[structs.NewServiceName(svc.Name, &svcMeta)] = struct{}{}
			continue
		}

		_, discoChains, chainErr := listDiscoveryChainNamesTxn(tx, ws, overrides, svcMeta)
		if chainErr != nil {
			return nil, fmt.Errorf("failed to get discovery chain names: %w", chainErr)
		}
		for _, sn := range discoChains {
			found[sn] = struct{}{}
		}
	}

	foundKeys := maps.SliceOfKeys(found)
	structs.ServiceList(foundKeys).Sort()
	return foundKeys, nil
}

// exportedToAnyPeer tells if the export has a consumer that is a peer.
func exportedToAnyPeer(svc *structs.ExportedService) bool {
	for _, consumer := range svc.Consumers {
		if consumer.Peer != "" {
			return true
		}
	}
	return false
}

// PeeringsForService gives the active peerings that the partition exports
// the service to. Connect proxies of the service use them. The function reads the
// exported-services config entries and keeps the entries for the service.
//
// TODO(peering): the function does all of the work on each read. If it is
// too slow, write an index with the peerings of each service.
func (s *Store) PeeringsForService(ws memdb.WatchSet, serviceName string, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.Peering, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringsForServiceTxn(tx, ws, serviceName, entMeta)
}

// peeringsForServiceTxn is PeeringsForService in tx. The index includes the
// index of the config entry, so that the caller can watch for a change.
func peeringsForServiceTxn(tx ReadTxn, ws memdb.WatchSet, serviceName string, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.Peering, error) {
	maxIdx, peerNames, err := peersForServiceTxn(tx, ws, serviceName, &entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read peers for service name %q: %w", serviceName, err)
	}

	var peerings []*pbpeering.Peering
	for _, name := range peerNames {
		readQuery := Query{
			Value:          name,
			EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(entMeta.PartitionOrDefault()),
		}
		idx, peering, readErr := peeringReadTxn(tx, ws, readQuery)
		if readErr != nil {
			return 0, nil, fmt.Errorf("failed to read peering: %w", readErr)
		}
		maxIdx = max(maxIdx, idx)
		if peering.IsActive() {
			peerings = append(peerings, peering)
		}
	}
	return maxIdx, peerings, nil
}

// TrustBundleListByService gives the trust bundles of all peers that get the
// service through a discovery chain target.
func (s *Store) TrustBundleListByService(ws memdb.WatchSet, service, dc string, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.PeeringTrustBundle, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	realSvc := structs.NewServiceName(service, &entMeta)
	maxIdx, chainNames, err := s.discoveryChainSourcesTxn(tx, ws, dc, realSvc)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to list all discovery chains referring to %q: %w", realSvc, err)
	}

	peerNames := make(map[string]struct{})
	for _, chainSvc := range chainNames {
		idx, peers, peerErr := peeringsForServiceTxn(tx, ws, chainSvc.Name, chainSvc.EnterpriseMeta)
		if peerErr != nil {
			return 0, nil, fmt.Errorf("failed to get peers for service %s: %w", chainSvc, peerErr)
		}
		maxIdx = max(maxIdx, idx)
		for _, peer := range peers {
			peerNames[peer.Name] = struct{}{}
		}
	}
	peerNamesSlice := maps.SliceOfKeys(peerNames)
	sort.Strings(peerNamesSlice)

	var resp []*pbpeering.PeeringTrustBundle
	for _, peerName := range peerNamesSlice {
		pq := Query{
			Value:          strings.ToLower(peerName),
			EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(entMeta.PartitionOrDefault()),
		}
		idx, trustBundle, readErr := peeringTrustBundleReadTxn(tx, ws, pq)
		if readErr != nil {
			return 0, nil, fmt.Errorf("failed to read trust bundle for peer %s: %w", peerName, readErr)
		}
		maxIdx = max(maxIdx, idx)
		if trustBundle != nil {
			resp = append(resp, trustBundle)
		}
	}
	return maxIdx, resp, nil
}

// PeeringTrustBundleList gives the trust bundles of all peers.
func (s *Store) PeeringTrustBundleList(ws memdb.WatchSet, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.PeeringTrustBundle, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringTrustBundleListTxn(tx, ws, entMeta)
}

// peeringTrustBundleListTxn is PeeringTrustBundleList in tx.
func peeringTrustBundleListTxn(tx ReadTxn, ws memdb.WatchSet, entMeta acl.EnterpriseMeta) (uint64, []*pbpeering.PeeringTrustBundle, error) {
	iter, err := tx.Get(tablePeeringTrustBundles, indexID+"_prefix", entMeta)
	if err != nil {
		return 0, nil, fmt.Errorf("failed peering trust bundle lookup: %w", err)
	}

	idx := maxIndexWatchTxn(tx, ws, partitionedIndexEntryName(tablePeeringTrustBundles, entMeta.PartitionOrDefault()))

	var result []*pbpeering.PeeringTrustBundle
	for entry := iter.Next(); entry != nil; entry = iter.Next() {
		result = append(result, asType[*pbpeering.PeeringTrustBundle](entry))
	}
	return idx, result, nil
}

// PeeringTrustBundleRead gives the trust bundle of the peer name in the
// query.
func (s *Store) PeeringTrustBundleRead(ws memdb.WatchSet, q Query) (uint64, *pbpeering.PeeringTrustBundle, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringTrustBundleReadTxn(tx, ws, q)
}

// peeringTrustBundleReadTxn is PeeringTrustBundleRead in tx. When there is
// no trust bundle, it gives the table index, so that the caller can watch
// for a change.
func peeringTrustBundleReadTxn(tx ReadTxn, ws memdb.WatchSet, q Query) (uint64, *pbpeering.PeeringTrustBundle, error) {
	watchCh, ptbRaw, err := tx.FirstWatch(tablePeeringTrustBundles, indexID, q)
	if err != nil {
		return 0, nil, fmt.Errorf("failed peering trust bundle lookup: %w", err)
	}
	ws.Add(watchCh)

	if ptbRaw == nil {
		return maxIndexWatchTxn(tx, ws, partitionedIndexEntryName(tablePeeringTrustBundles, q.PartitionOrDefault())), nil, nil
	}
	ptb := asType[*pbpeering.PeeringTrustBundle](ptbRaw)
	return ptb.ModifyIndex, ptb, nil
}

// PeeringTrustBundleWrite writes ptb, and puts its root certificates in the
// peering. It replaces the trust bundle of the peer name. The peering must
// exist.
func (s *Store) PeeringTrustBundleWrite(idx uint64, ptb *pbpeering.PeeringTrustBundle) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if ptb.PeerName == "" {
		return errors.New("missing peer name")
	}
	q := Query{
		Value:          ptb.PeerName,
		EnterpriseMeta: *structs.NodeEnterpriseMetaInPartition(ptb.Partition),
	}
	if err := updatePeeringCAsTxn(tx, idx, q, ptb.RootPEMs); err != nil {
		return err
	}

	existingRaw, err := tx.First(tablePeeringTrustBundles, indexID, q)
	if err != nil {
		return fmt.Errorf("failed peering trust bundle lookup: %w", err)
	}
	ptb.CreateIndex = idx
	if existingRaw != nil {
		ptb.CreateIndex = asType[*pbpeering.PeeringTrustBundle](existingRaw).CreateIndex
	}
	ptb.ModifyIndex = idx

	if stepErr := tx.Insert(tablePeeringTrustBundles, ptb); stepErr != nil {
		return fmt.Errorf("failed inserting peering trust bundle: %w", stepErr)
	}
	if stepErr := updatePeeringTrustBundlesTableIndexes(tx, idx, ptb.PartitionOrDefault()); stepErr != nil {
		return stepErr
	}
	return tx.Commit()
}

// updatePeeringCAsTxn puts the root certificates in the peering with the
// name in the query.
func updatePeeringCAsTxn(tx WriteTxn, idx uint64, q Query, rootPEMs []string) error {
	_, existingPeering, err := peeringReadTxn(tx, nil, q)
	if err != nil {
		return err
	}
	if existingPeering == nil {
		return fmt.Errorf("cannot write peering trust bundle for unknown peering %s", q.Value)
	}
	// Do not change a peering that has a deletion mark. This stops new
	// peering tokens until the deletion is complete.
	if existingPeering.State == pbpeering.PeeringState_DELETING {
		return errors.New("cannot write to peering that is marked for deletion")
	}

	clone := clonePeering(existingPeering)
	pems := make([]string, 0, len(rootPEMs))
	for _, pem := range rootPEMs {
		pems = append(pems, lib.EnsureTrailingNewline(pem))
	}
	clone.PeerCAPems = pems
	clone.ModifyIndex = idx

	if stepErr := tx.Insert(tablePeering, clone); stepErr != nil {
		return fmt.Errorf("failed inserting peering: %w", stepErr)
	}
	return updatePeeringTableIndexes(tx, idx, clone.PartitionOrDefault())
}

// PeeringTrustBundleDelete deletes the trust bundle of the peer name in the
// query.
func (s *Store) PeeringTrustBundleDelete(idx uint64, q Query) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	existing, err := tx.First(tablePeeringTrustBundles, indexID, q)
	if err != nil {
		return fmt.Errorf("failed peering trust bundle lookup: %w", err)
	}
	if existing == nil {
		return nil
	}

	if stepErr := tx.Delete(tablePeeringTrustBundles, existing); stepErr != nil {
		return fmt.Errorf("failed deleting peering trust bundle: %w", stepErr)
	}
	if stepErr := updatePeeringTrustBundlesTableIndexes(tx, idx, q.PartitionOrDefault()); stepErr != nil {
		return stepErr
	}
	return tx.Commit()
}

// Peerings gives the peerings of the snapshot.
func (s *Snapshot) Peerings() (memdb.ResultIterator, error) {
	return s.tx.Get(tablePeering, indexName)
}

// PeeringTrustBundles gives the trust bundles of the snapshot.
func (s *Snapshot) PeeringTrustBundles() (memdb.ResultIterator, error) {
	return s.tx.Get(tablePeeringTrustBundles, indexID)
}

// PeeringSecrets gives the peering secrets of the snapshot.
func (s *Snapshot) PeeringSecrets() (memdb.ResultIterator, error) {
	return s.tx.Get(tablePeeringSecrets, indexID)
}

// Peering restores a peering from a snapshot.
func (r *Restore) Peering(p *pbpeering.Peering) error {
	if err := r.tx.Insert(tablePeering, p); err != nil {
		return fmt.Errorf("failed restoring peering: %w", err)
	}
	return updatePeeringTableIndexes(r.tx, p.ModifyIndex, p.PartitionOrDefault())
}

// PeeringTrustBundle restores a trust bundle from a snapshot.
func (r *Restore) PeeringTrustBundle(ptb *pbpeering.PeeringTrustBundle) error {
	if err := r.tx.Insert(tablePeeringTrustBundles, ptb); err != nil {
		return fmt.Errorf("failed restoring peering trust bundle: %w", err)
	}
	return updatePeeringTrustBundlesTableIndexes(r.tx, ptb.ModifyIndex, ptb.PartitionOrDefault())
}

// PeeringSecrets restores peering secrets from a snapshot, and records
// their UUIDs.
func (r *Restore) PeeringSecrets(p *pbpeering.PeeringSecrets) error {
	if err := r.tx.Insert(tablePeeringSecrets, p); err != nil {
		return fmt.Errorf("failed restoring peering secrets: %w", err)
	}
	for _, id := range secretUUIDs(p) {
		if err := r.tx.Insert(tablePeeringSecretUUIDs, id); err != nil {
			return fmt.Errorf("failed restoring peering secret UUIDs: %w", err)
		}
	}
	return nil
}

// peersForServiceTxn gives the names of all peers that the partition
// exports the service to.
func peersForServiceTxn(
	tx ReadTxn,
	ws memdb.WatchSet,
	serviceName string,
	entMeta *acl.EnterpriseMeta,
) (idx uint64, peers []string, err error) {
	if entMeta == nil {
		entMeta = acl.DefaultEnterpriseMeta()
	}
	entMeta.Normalize()

	// The exported-services config entries are in the default namespace of
	// each partition.
	partitionMeta := structs.DefaultEnterpriseMetaInPartition(entMeta.PartitionOrDefault())
	idx, exportedServices, err := getSimplifiedExportedServices(tx, ws, nil, *partitionMeta)
	if err != nil {
		return 0, nil, err
	}
	if exportedServices == nil {
		return idx, nil, nil
	}

	targetIdx := exportForService(exportedServices.Services, serviceName, entMeta.NamespaceOrDefault())
	if targetIdx < 0 {
		return idx, nil, nil
	}
	for _, c := range exportedServices.Services[targetIdx].Consumers {
		if c.Peer != "" {
			peers = append(peers, c.Peer)
		}
	}
	return idx, peers, nil
}

// exportForService gives the index of the export that applies to the
// service, or -1. An export can have a wildcard namespace and service, an
// exact namespace and a wildcard service, or an exact namespace and service.
// An exact match has precedence over a wildcard, as with intentions.
func exportForService(services []structs.ExportedService, serviceName, namespace string) int {
	wildcardNamespaceIdx, wildcardServiceIdx, exactMatchIdx := -1, -1, -1
	for i := range services {
		svc := &services[i]
		sameNamespace := acl.EqualNamespaces(svc.Namespace, namespace)
		switch {
		case svc.Namespace == structs.WildcardSpecifier:
			wildcardNamespaceIdx = i
		case svc.Name == structs.WildcardSpecifier && sameNamespace:
			wildcardServiceIdx = i
		case svc.Name == serviceName && sameNamespace:
			exactMatchIdx = i
		default:
		}
	}
	switch {
	case exactMatchIdx >= 0:
		return exactMatchIdx
	case wildcardServiceIdx >= 0:
		return wildcardServiceIdx
	default:
		return wildcardNamespaceIdx
	}
}

// PeeringListDeleted gives the peerings that have a deletion mark.
func (s *Store) PeeringListDeleted(ws memdb.WatchSet) (uint64, []*pbpeering.Peering, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	return peeringListDeletedTxn(tx, ws)
}

// peeringListDeletedTxn does the work of PeeringListDeleted in tx. It watches
// the index entry of the peering table, which changes with each peering.
func peeringListDeletedTxn(tx ReadTxn, ws memdb.WatchSet) (uint64, []*pbpeering.Peering, error) {
	iter, err := tx.Get(tablePeering, indexDeleted, BoolQuery{Value: true})
	if err != nil {
		return 0, nil, fmt.Errorf("failed peering lookup: %w", err)
	}

	idx := maxIndexWatchTxn(tx, ws, tablePeering)

	var result []*pbpeering.Peering
	for t := iter.Next(); t != nil; t = iter.Next() {
		result = append(result, asType[*pbpeering.Peering](t))
	}
	return idx, result, nil
}
