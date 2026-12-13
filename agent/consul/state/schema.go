// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/lib/assert"
)

// newDBSchema creates and returns the memdb schema for the Store.
func newDBSchema() *memdb.DBSchema {
	db := &memdb.DBSchema{Tables: make(map[string]*memdb.TableSchema)}

	addTableSchemas(db,
		authMethodsTableSchema(),
		autopilotConfigTableSchema(),
		bindingRulesTableSchema(),
		caBuiltinProviderTableSchema(),
		caConfigTableSchema(),
		caRootTableSchema(),
		checksTableSchema(),
		configTableSchema(),
		coordinatesTableSchema(),
		federationStateTableSchema(),
		freeVirtualIPTableSchema(),
		gatewayServicesTableSchema(),
		indexTableSchema(),
		intentionsTableSchema(),
		kindServiceNameTableSchema(),
		kvsTableSchema(),
		meshTopologyTableSchema(),
		nodesTableSchema(),
		peeringTableSchema(),
		peeringTrustBundlesTableSchema(),
		peeringSecretsTableSchema(),
		peeringSecretUUIDsTableSchema(),
		policiesTableSchema(),
		preparedQueriesTableSchema(),
		rolesTableSchema(),
		servicesTableSchema(),
		serviceVirtualIPTableSchema(),
		sessionChecksTableSchema(),
		sessionsTableSchema(),
		systemMetadataTableSchema(),
		tokensTableSchema(),
		tombstonesTableSchema(),
		usageTableSchema(),
	)
	withEnterpriseSchema(db)
	return db
}

// addTableSchemas adds the table schemas to the database schema. Each table
// name must be unique.
func addTableSchemas(db *memdb.DBSchema, schemas ...*memdb.TableSchema) {
	for _, schema := range schemas {
		_, found := db.Tables[schema.Name]
		assert.That(!found, "duplicate table name: "+schema.Name)
		db.Tables[schema.Name] = schema
	}
}

// IndexEntry keeps a record of the last index of a table or entity within a table.
type IndexEntry struct {
	Key   string
	Value uint64
}

const (
	tableIndex   = "index"
	indexDeleted = "deleted"
)

// indexTableSchema gives the schema of the index table. The table keeps the
// last Raft index of each table, and of some entities in a table.
//
// A table without tombstones needs the index table. When a transaction
// deletes the newest items of such a table, the maximum index of its items
// goes down. The index table keeps the index of the last change, also when
// the change is a delete.
func indexTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tableIndex,
		Indexes: map[string]*memdb.IndexSchema{
			indexID: {
				Name:         indexID,
				AllowMissing: false,
				Unique:       true,
				Indexer: indexerSingle[string, *IndexEntry]{
					readIndex:  indexFromString,
					writeIndex: indexNameFromIndexEntry,
				},
			},
		},
	}
}

func indexNameFromIndexEntry(e *IndexEntry) ([]byte, error) {
	if e.Key == "" {
		return nil, errMissingValueForIndex
	}

	var b indexBuilder
	b.String(strings.ToLower(e.Key))
	return b.Bytes(), nil
}

func indexFromString(s string) ([]byte, error) {
	var b indexBuilder
	b.String(strings.ToLower(s))
	return b.Bytes(), nil
}

func indexDeletedFromBoolQuery(q BoolQuery) ([]byte, error) {
	var b indexBuilder
	b.Bool(q.Value)
	return b.Bytes(), nil
}

type enterpriseIndexable interface {
	partitionIndexable
	namespaceIndexable
}

type partitionIndexable interface {
	PartitionOrDefault() string
}

type namespaceIndexable interface {
	NamespaceOrDefault() string
}
