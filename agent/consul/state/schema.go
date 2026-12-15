// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"strings"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/acl"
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
		kindServiceNameTableSchema(),
		kvsTableSchema(),
		namespacesTableSchema(),
		partitionsTableSchema(),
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

// indexWithNamespace gives an index function that puts the namespace after
// the key of fn (ADR-0024). A query in the wildcard namespace gets no
// namespace part. memdb finds each key that starts with the query key, so
// that query finds the key in each namespace.
func indexWithNamespace[T enterpriseIndexable](
	fn func(T) ([]byte, error), // semscope: allow(NASA-P10-09) each schema gives a named index function.
) func(T) ([]byte, error) { // semscope: allow(NASA-P10-09) the result is an index function of a schema.
	return func(e T) ([]byte, error) {
		v, err := fn(e)
		if err != nil {
			return nil, err
		}
		partition, ns := e.PartitionOrDefault(), e.NamespaceOrDefault()
		b := newIndexBuilder(len(v) + len(partition) + len(ns) + 2)
		b.Raw(v)
		addTenancy(b, partition, ns)
		return b.Bytes(), nil
	}
}

// addTenancy adds the partition part and the namespace part of a key to b
// (ADR-0025). The partition comes first. A wildcard adds nothing for its
// part. The wildcard partition adds no namespace part, because a key cannot
// skip the partition part. See indexWithNamespace.
func addTenancy(b *indexBuilder, partition, ns string) {
	partition = strings.ToLower(acl.PartitionOrDefault(partition))
	if partition == acl.WildcardPartitionName {
		return
	}
	b.String(partition)
	ns = strings.ToLower(ns)
	if ns == acl.WildcardName {
		return
	}
	b.String(ns)
}

// inTenancy gives an iterator that keeps only the objects in the partition
// and the namespace. A wildcard keeps all values of its part. Use it for a
// prefix query that cannot put the partition and the namespace in its key
// (ADR-0024, ADR-0025).
func inTenancy(iter memdb.ResultIterator, partition, ns string) memdb.ResultIterator {
	partition = strings.ToLower(acl.PartitionOrDefault(partition))
	ns = strings.ToLower(ns)
	if partition == acl.WildcardPartitionName && ns == acl.WildcardName {
		return iter
	}
	return memdb.NewFilterIterator(iter, func(raw interface{}) bool {
		obj, ok := raw.(enterpriseIndexable)
		assert.That(ok, "a table in a namespace holds values with a partition and a namespace")
		if partition != acl.WildcardPartitionName && strings.ToLower(obj.PartitionOrDefault()) != partition {
			return true
		}
		return ns != acl.WildcardName && strings.ToLower(obj.NamespaceOrDefault()) != ns
	})
}
