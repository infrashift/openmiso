// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"maps"
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/structs"
)

const (
	tableACLTokens       = "acl-tokens"
	tableACLPolicies     = "acl-policies"
	tableACLRoles        = "acl-roles"
	tableACLBindingRules = "acl-binding-rules"
	tableACLAuthMethods  = "acl-auth-methods"

	indexAccessor      = "accessor"
	indexPolicies      = "policies"
	indexRoles         = "roles"
	indexServiceName   = "service-name"
	indexAuthMethod    = "authmethod"
	indexLocality      = "locality"
	indexName          = "name"
	indexExpiresGlobal = "expires-global"
	indexExpiresLocal  = "expires-local"
)

func tokensTableSchema() *memdb.TableSchema {
	indexes := tokenIDIndexes()
	maps.Copy(indexes, tokenLinkIndexes())
	maps.Copy(indexes, tokenLocalityIndexes())
	return &memdb.TableSchema{Name: tableACLTokens, Indexes: indexes}
}

// tokenIDIndexes gives the indexes of the token IDs.
func tokenIDIndexes() map[string]*memdb.IndexSchema {
	return map[string]*memdb.IndexSchema{
		indexAccessor: {
			Name:         indexAccessor,
			AllowMissing: false,
			Unique:       true,
			Indexer: indexerSingle[string, *structs.ACLToken]{
				readIndex:  indexFromUUIDString,
				writeIndex: indexAccessorIDFromACLToken,
			},
		},
		indexID: {
			Name:         indexID,
			AllowMissing: false,
			Unique:       true,
			Indexer: indexerSingle[string, *structs.ACLToken]{
				readIndex:  indexFromStringCaseSensitive,
				writeIndex: indexSecretIDFromACLToken,
			},
		},
	}
}

// tokenLinkIndexes gives the indexes of the policies, roles and auth
// methods of the tokens.
func tokenLinkIndexes() map[string]*memdb.IndexSchema {
	return map[string]*memdb.IndexSchema{
		indexPolicies: {
			Name: indexPolicies,
			// The anonymous token has no policies.
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerMulti[Query, *structs.ACLToken]{
				readIndex:       indexFromUUIDQuery,
				writeIndexMulti: indexPoliciesFromACLToken,
			},
		},
		indexRoles: {
			Name:         indexRoles,
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerMulti[Query, *structs.ACLToken]{
				readIndex:       indexFromUUIDQuery,
				writeIndexMulti: indexRolesFromACLToken,
			},
		},
		indexAuthMethod: {
			Name:         indexAuthMethod,
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerSingleWithPrefix[AuthMethodQuery, *structs.ACLToken, any]{
				readIndex:   indexFromAuthMethodQuery,
				writeIndex:  indexAuthMethodFromACLToken,
				prefixIndex: prefixIndexFromAuthMethodQuery,
			},
		},
	}
}

// tokenLocalityIndexes gives the indexes of the locality, the expiry times
// and the service names of the tokens.
func tokenLocalityIndexes() map[string]*memdb.IndexSchema {
	return map[string]*memdb.IndexSchema{
		indexLocality: {
			Name:         indexLocality,
			AllowMissing: false,
			Unique:       false,
			Indexer: indexerSingle[BoolQuery, *structs.ACLToken]{
				readIndex:  indexFromBoolQuery,
				writeIndex: indexLocalFromACLToken,
			},
		},
		indexExpiresGlobal: {
			Name:         indexExpiresGlobal,
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerSingle[*TimeQuery, *structs.ACLToken]{
				readIndex:  indexFromTimeQuery,
				writeIndex: indexExpiresGlobalFromACLToken,
			},
		},
		indexExpiresLocal: {
			Name:         indexExpiresLocal,
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerSingle[*TimeQuery, *structs.ACLToken]{
				readIndex:  indexFromTimeQuery,
				writeIndex: indexExpiresLocalFromACLToken,
			},
		},
		indexServiceName: {
			Name:         indexServiceName,
			AllowMissing: true,
			Unique:       false,
			Indexer: indexerMulti[Query, *structs.ACLToken]{
				readIndex:       indexFromNamespacedQuery,
				writeIndexMulti: indexServiceNameFromACLToken,
			},
		},
	}
}

func policiesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableACLPolicies,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.UUIDFieldIndex{
					Field: "ID",
				},
			},
			indexName: {
				Name:         indexName,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *structs.ACLPolicy, any]{
					readIndex:   indexFromNamespacedQuery,
					writeIndex:  indexNameFromACLPolicy,
					prefixIndex: prefixIndexFromQuery,
				},
			},
		},
	}
}

func indexNameFromACLPolicy(p *structs.ACLPolicy) ([]byte, error) {
	if p.Name == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(p.Name))
	addTenancy(&b, p.PartitionOrDefault(), p.NamespaceOrDefault())
	return b.Bytes(), nil
}

func rolesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableACLRoles,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.UUIDFieldIndex{
					Field: "ID",
				},
			},
			indexName: {
				Name:         indexName,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingleWithPrefix[Query, *structs.ACLRole, any]{
					readIndex:   indexFromNamespacedQuery,
					writeIndex:  indexNameFromACLRole,
					prefixIndex: prefixIndexFromQuery,
				},
			},
			indexPolicies: {
				Name: indexPolicies,
				// The anonymous token has no policies.
				AllowMissing: true,
				Unique:       false,
				Indexer: indexerMulti[Query, *structs.ACLRole]{
					readIndex:       indexFromUUIDQuery,
					writeIndexMulti: multiIndexPolicyFromACLRole,
				},
			},
		},
	}
}

func indexNameFromACLRole(r *structs.ACLRole) ([]byte, error) {
	if r.Name == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(r.Name))
	addTenancy(&b, r.PartitionOrDefault(), r.NamespaceOrDefault())
	return b.Bytes(), nil
}

func indexFromUUIDQuery(q Query) ([]byte, error) {
	return uuidStringToBytes(q.Value)
}

// prefixIndexFromUUIDWithPeerQuery gives the prefix key of a query for the
// node ID: the peer name, the partition and the first part of the ID. See
// addNodePrefix.
func prefixIndexFromUUIDWithPeerQuery(q Query) ([]byte, error) {
	var b indexBuilder
	if err := addNodePrefix(&b, q.PeerOrEmpty(), q.PartitionOrDefault()); err != nil {
		return nil, err
	}
	uuidBytes, err := variableLengthUUIDStringToBytes(q.Value)
	if err != nil {
		return nil, err
	}
	return append(b.Bytes(), uuidBytes...), nil
}

func multiIndexPolicyFromACLRole(r *structs.ACLRole) ([][]byte, error) {
	count := len(r.Policies)
	if count == 0 {
		return nil, errMissingValueForIndex
	}

	vals := make([][]byte, 0, count)
	for _, link := range r.Policies {
		v, err := uuidStringToBytes(link.ID)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}

	return vals, nil
}

func bindingRulesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableACLBindingRules,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[string, *structs.ACLBindingRule]{
					readIndex:  indexFromUUIDString,
					writeIndex: indexIDFromACLBindingRule,
				},
			},
			indexAuthMethod: {
				Name:         indexAuthMethod,
				AllowMissing: false,
				Unique:       false,
				Indexer: indexerSingle[Query, *structs.ACLBindingRule]{
					readIndex:  indexFromNamespacedQuery,
					writeIndex: indexAuthMethodFromACLBindingRule,
				},
			},
		},
	}
}

func indexIDFromACLBindingRule(r *structs.ACLBindingRule) ([]byte, error) {
	vv, err := uuidStringToBytes(r.ID)
	if err != nil {
		return nil, err
	}

	return vv, err
}

func indexAuthMethodFromACLBindingRule(r *structs.ACLBindingRule) ([]byte, error) {
	if r.AuthMethod == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(r.AuthMethod))
	addTenancy(&b, r.PartitionOrDefault(), r.NamespaceOrDefault())
	return b.Bytes(), nil
}

func indexFromUUIDString(raw string) ([]byte, error) {
	uuid, err := uuidStringToBytes(raw)
	if err != nil {
		return nil, err
	}
	var b indexBuilder
	b.Raw(uuid)
	return b.Bytes(), nil
}

func indexAccessorIDFromACLToken(t *structs.ACLToken) ([]byte, error) {
	if t.AccessorID == "" {
		return nil, errMissingValueForIndex
	}

	uuid, err := uuidStringToBytes(t.AccessorID)
	if err != nil {
		return nil, err
	}
	var b indexBuilder
	b.Raw(uuid)
	return b.Bytes(), nil
}

func indexSecretIDFromACLToken(t *structs.ACLToken) ([]byte, error) {
	if t.SecretID == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(t.SecretID)
	return b.Bytes(), nil
}

func indexFromStringCaseSensitive(s string) ([]byte, error) {
	var b indexBuilder
	b.String(s)
	return b.Bytes(), nil
}

func indexPoliciesFromACLToken(token *structs.ACLToken) ([][]byte, error) {
	links := token.Policies

	numLinks := len(links)
	if numLinks == 0 {
		return nil, errMissingValueForIndex
	}

	vals := make([][]byte, numLinks)

	for i, link := range links {
		id, err := uuidStringToBytes(link.ID)
		if err != nil {
			return nil, err
		}
		vals[i] = id
	}

	return vals, nil
}

func indexRolesFromACLToken(token *structs.ACLToken) ([][]byte, error) {
	links := token.Roles

	numLinks := len(links)
	if numLinks == 0 {
		return nil, errMissingValueForIndex
	}

	vals := make([][]byte, numLinks)

	for i, link := range links {
		id, err := uuidStringToBytes(link.ID)
		if err != nil {
			return nil, err
		}
		vals[i] = id
	}

	return vals, nil
}

func indexFromBoolQuery(q BoolQuery) ([]byte, error) {
	var b indexBuilder
	b.Bool(q.Value)
	return b.Bytes(), nil
}

func indexLocalFromACLToken(token *structs.ACLToken) ([]byte, error) {
	var b indexBuilder
	b.Bool(token.Local)
	return b.Bytes(), nil
}

func indexFromTimeQuery(q *TimeQuery) ([]byte, error) {
	var b indexBuilder
	b.Time(q.Value)
	return b.Bytes(), nil
}

func indexExpiresLocalFromACLToken(token *structs.ACLToken) ([]byte, error) {
	return indexExpiresFromACLToken(token, true)
}

func indexExpiresGlobalFromACLToken(token *structs.ACLToken) ([]byte, error) {
	return indexExpiresFromACLToken(token, false)
}

func indexExpiresFromACLToken(t *structs.ACLToken, local bool) ([]byte, error) {
	if t.Local != local {
		return nil, errMissingValueForIndex
	}
	if !t.HasExpirationTime() {
		return nil, errMissingValueForIndex
	}
	if t.ExpirationTime.Unix() < 0 {
		return nil, fmt.Errorf("token expiration time cannot be before the unix epoch: %s", t.ExpirationTime)
	}

	var b indexBuilder
	b.Time(*t.ExpirationTime)
	return b.Bytes(), nil
}

func indexServiceNameFromACLToken(token *structs.ACLToken) ([][]byte, error) {
	vals := make([][]byte, 0, len(token.ServiceIdentities))
	for _, id := range token.ServiceIdentities {
		if id != nil && id.ServiceName != "" {
			var b indexBuilder
			b.String(strings.ToLower(id.ServiceName))
			addTenancy(&b, token.PartitionOrDefault(), token.NamespaceOrDefault())
			vals = append(vals, b.Bytes())
		}
	}
	if len(vals) == 0 {
		return nil, errMissingValueForIndex
	}
	return vals, nil
}

func authMethodsTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableACLAuthMethods,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[Query, *structs.ACLAuthMethod]{
					readIndex:  indexFromNamespacedQuery,
					writeIndex: indexNameFromACLAuthMethod,
				},
			},
		},
	}
}

func indexNameFromACLAuthMethod(m *structs.ACLAuthMethod) ([]byte, error) {
	if m.Name == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(m.Name))
	addTenancy(&b, m.PartitionOrDefault(), m.NamespaceOrDefault())
	return b.Bytes(), nil
}
