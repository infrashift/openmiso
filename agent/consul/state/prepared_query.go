// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"errors"
	"fmt"

	"github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/consul/prepared_query"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
)

const (
	// tablePreparedQueries is the name of the prepared queries table.
	tablePreparedQueries = "prepared-queries"

	// indexTemplate is the index of the prepared query templates.
	indexTemplate = "template"
)

// preparedQueriesTableSchema gives the table schema of the prepared queries.
func preparedQueriesTableSchema() *memdb.TableSchema {
	return &memdb.TableSchema{
		Name: tablePreparedQueries,
		Indexes: map[string]*memdb.IndexSchema{
			"id": {
				Name:         "id",
				AllowMissing: false,
				Unique:       true,
				Indexer: &memdb.UUIDFieldIndex{
					Field: "ID",
				},
			},
			indexName: {
				Name:         indexName,
				AllowMissing: true,
				Unique:       true,
				Indexer: &memdb.StringFieldIndex{
					Field:     fieldName,
					Lowercase: true,
				},
			},
			indexTemplate: {
				Name:         indexTemplate,
				AllowMissing: true,
				Unique:       true,
				Indexer:      &PreparedQueryIndex{},
			},
			"session": {
				Name:         "session",
				AllowMissing: true,
				Unique:       false,
				Indexer: &memdb.UUIDFieldIndex{
					Field: "Session",
				},
			},
		},
	}
}

// isUUID reports whether str has the form of a UUID. A UUID has 32
// hexadecimal digits in groups of 8, 4, 4, 4 and 12, with "-" between them.
func isUUID(str string) bool {
	const uuidLen = 36
	if len(str) != uuidLen {
		return false
	}
	for i := 0; i < uuidLen; i++ {
		c := str[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isHexDigit(c) {
				return false
			}
		}
	}
	return true
}

// isHexDigit reports whether c is a hexadecimal digit, in uppercase or
// lowercase.
func isHexDigit(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

// queryWrapper is a prepared query with its compiled template, in the form
// that the store holds.
type queryWrapper struct {
	// The struct embeds the PreparedQuery, so that the UUID field index can
	// read the ID field.
	*structs.PreparedQuery

	// ct is the compiled template, or nil for a query that is not a
	// template. The store updates it each time the query changes.
	ct *prepared_query.CompiledTemplate
}

// toPreparedQuery gives the prepared query of a value of the table, or nil
// for nil.
func toPreparedQuery(wrapped interface{}) *structs.PreparedQuery {
	if wrapped == nil {
		return nil
	}
	return asType[*queryWrapper](wrapped).PreparedQuery
}

// PreparedQueries gives all the prepared queries of the snapshot.
func (s *Snapshot) PreparedQueries() (structs.PreparedQueries, error) {
	queries, err := s.tx.Get(tablePreparedQueries, "id")
	if err != nil {
		return nil, err
	}

	var ret structs.PreparedQueries
	for wrapped := queries.Next(); wrapped != nil; wrapped = queries.Next() {
		ret = append(ret, toPreparedQuery(wrapped))
	}
	return ret, nil
}

// compileIfTemplate gives the compiled template of a query, or nil for a
// query that is not a template.
func compileIfTemplate(query *structs.PreparedQuery) (*prepared_query.CompiledTemplate, error) {
	if !prepared_query.IsTemplate(query) {
		return nil, nil
	}
	ct, err := prepared_query.Compile(query)
	if err != nil {
		return nil, fmt.Errorf("failed compiling template: %w", err)
	}
	return ct, nil
}

// PreparedQuery adds a prepared query from a snapshot. For other inserts,
// use PreparedQuerySet.
func (s *Restore) PreparedQuery(query *structs.PreparedQuery) error {
	ct, err := compileIfTemplate(query)
	if err != nil {
		return err
	}
	if err := s.tx.Insert(tablePreparedQueries, &queryWrapper{query, ct}); err != nil {
		return fmt.Errorf("failed restoring prepared query: %w", err)
	}
	if err := indexUpdateMaxTxn(s.tx, query.ModifyIndex, tablePreparedQueries); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// PreparedQuerySet makes or updates a prepared query.
func (s *Store) PreparedQuerySet(idx uint64, query *structs.PreparedQuery) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := preparedQuerySetTxn(tx, idx, query); err != nil {
		return err
	}

	return tx.Commit()
}

// preparedQuerySetTxn makes or updates a prepared query and the table index
// in the transaction tx.
//
// The store does not examine the service or the token of the query. The
// execute operation examines them. This prevents a bootstrap problem, where
// each part needs the other first.
func preparedQuerySetTxn(tx WriteTxn, idx uint64, query *structs.PreparedQuery) error {
	if query.ID == "" {
		return ErrMissingQueryID
	}

	wrapped, err := tx.First(tablePreparedQueries, "id", query.ID)
	if err != nil {
		return fmt.Errorf("failed prepared query lookup: %w", err)
	}
	current := toPreparedQuery(wrapped)

	// Read the current index before the write: current and query can be
	// the same object.
	createIndex := idx
	if current != nil {
		createIndex = current.CreateIndex
	}
	query.CreateIndex = createIndex
	query.ModifyIndex = idx

	err = validateQueryNameTxn(tx, query, current)
	if err != nil {
		return err
	}
	err = validateQuerySessionTxn(tx, query)
	if err != nil {
		return err
	}

	ct, err := compileIfTemplate(query)
	if err != nil {
		return err
	}
	if err := tx.Insert(tablePreparedQueries, &queryWrapper{query, ct}); err != nil {
		return fmt.Errorf("failed inserting prepared query: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tablePreparedQueries, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}
	return nil
}

// validateQueryNameTxn makes sure that no other query has the name of the
// query. A template with an empty name must be the only template with an
// empty name. current is the stored query with the same ID, or nil.
func validateQueryNameTxn(tx WriteTxn, query, current *structs.PreparedQuery) error {
	index, msg := "", ""
	switch {
	case query.Name != "":
		index, msg = indexName, fmt.Sprintf("name '%s' aliases an existing query name", query.Name)
	case prepared_query.IsTemplate(query):
		index, msg = indexTemplate, "a query template with an empty name already exists"
	}
	if index != "" {
		wrapped, err := tx.First(tablePreparedQueries, index, query.Name)
		if err != nil {
			return fmt.Errorf("failed prepared query lookup: %w", err)
		}
		other := toPreparedQuery(wrapped)
		if other != nil && (current == nil || current.ID != other.ID) {
			return errors.New(msg)
		}
	}
	return validateQueryNameNotIDTxn(tx, query)
}

// validateQueryNameNotIDTxn makes sure that the name of the query is not
// the ID of a different query.
//
// A lookup accepts an ID or a name, and tries the ID first. But a query
// with the ID of a different query as its name tries to take that query,
// so the store refuses it. The UUID index refuses a value that is
// not a UUID, so examine the form of the name first.
func validateQueryNameNotIDTxn(tx WriteTxn, query *structs.PreparedQuery) error {
	if !isUUID(query.Name) {
		return nil
	}
	wrapped, err := tx.First(tablePreparedQueries, "id", query.Name)
	if err != nil {
		return fmt.Errorf("failed prepared query lookup: %w", err)
	}
	if wrapped != nil {
		return fmt.Errorf("name '%s' aliases an existing query ID", query.Name)
	}
	return nil
}

// validateQuerySessionTxn makes sure that the session of the query exists.
func validateQuerySessionTxn(tx WriteTxn, query *structs.PreparedQuery) error {
	if query.Session == "" {
		return nil
	}
	sess, err := tx.First(tableSessions, indexID, Query{Value: query.Session, EnterpriseMeta: *structs.DefaultEnterpriseMetaInDefaultPartition()})
	if err != nil {
		return fmt.Errorf("invalid session: %w", err)
	}
	if sess == nil {
		return fmt.Errorf("invalid session %#v", query.Session)
	}
	return nil
}

// PreparedQueryDelete deletes the query with the ID.
func (s *Store) PreparedQueryDelete(idx uint64, queryID string) error {
	tx := s.db.WriteTxn(idx)
	defer tx.Abort()

	if err := preparedQueryDeleteTxn(tx, idx, queryID); err != nil {
		return fmt.Errorf("failed prepared query delete: %w", err)
	}

	return tx.Commit()
}

// preparedQueryDeleteTxn deletes a prepared query and updates the table
// index in the transaction tx.
func preparedQueryDeleteTxn(tx WriteTxn, idx uint64, queryID string) error {
	wrapped, err := tx.First(tablePreparedQueries, "id", queryID)
	if err != nil {
		return fmt.Errorf("failed prepared query lookup: %w", err)
	}
	if wrapped == nil {
		return nil
	}

	if err := tx.Delete(tablePreparedQueries, wrapped); err != nil {
		return fmt.Errorf("failed prepared query delete: %w", err)
	}
	if err := tx.Insert(tableIndex, &IndexEntry{tablePreparedQueries, idx}); err != nil {
		return fmt.Errorf("failed updating index: %w", err)
	}

	return nil
}

// PreparedQueryGet gives the prepared query with the ID.
func (s *Store) PreparedQueryGet(ws memdb.WatchSet, queryID string) (uint64, *structs.PreparedQuery, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxn(tx, tablePreparedQueries)

	watchCh, wrapped, err := tx.FirstWatch(tablePreparedQueries, "id", queryID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed prepared query lookup: %w", err)
	}
	ws.Add(watchCh)
	return idx, toPreparedQuery(wrapped), nil
}

// PreparedQueryResolve gives the prepared query with the ID or the name.
// For a name that finds a template, it gives the rendered template.
func (s *Store) PreparedQueryResolve(queryIDOrName string, source *structs.QuerySource) (uint64, *structs.PreparedQuery, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxn(tx, tablePreparedQueries)

	// Refuse an empty value. It does not match an ID, and the schema
	// does not find a query with an empty name. But the check makes sure
	// that the store does not give the first query without a name.
	if queryIDOrName == "" {
		return 0, nil, ErrMissingQueryID
	}

	query, err := queryByIDTxn(tx, queryIDOrName)
	if err != nil {
		return 0, nil, err
	}
	if query != nil {
		if prepared_query.IsTemplate(query) {
			return idx, nil, fmt.Errorf("prepared query templates can only be resolved up by name, not by ID")
		}
		return idx, query, nil
	}

	// Then find an exact name: usual for a static query, and also possible
	// for a template. Then find the longest template prefix.
	wrapped, err := tx.First(tablePreparedQueries, indexName, queryIDOrName)
	if err != nil {
		return 0, nil, fmt.Errorf("failed prepared query lookup: %w", err)
	}
	if wrapped == nil {
		wrapped, err = tx.LongestPrefix(tablePreparedQueries, "template_prefix", queryIDOrName)
		if err != nil {
			return 0, nil, fmt.Errorf("failed prepared query lookup: %w", err)
		}
	}
	if wrapped == nil {
		return idx, nil, nil
	}
	query, err = renderIfTemplate(asType[*queryWrapper](wrapped), queryIDOrName, source)
	return idx, query, err
}

// queryByIDTxn gives the query with the ID queryIDOrName, or nil. The UUID
// index refuses a value that is not a UUID, so the function examines the
// form first.
func queryByIDTxn(tx ReadTxn, queryIDOrName string) (*structs.PreparedQuery, error) {
	if !isUUID(queryIDOrName) {
		return nil, nil
	}
	wrapped, err := tx.First(tablePreparedQueries, "id", queryIDOrName)
	if err != nil {
		return nil, fmt.Errorf("failed prepared query lookup: %w", err)
	}
	return toPreparedQuery(wrapped), nil
}

// renderIfTemplate gives the rendered template of a template query, or the
// query itself for a static query.
func renderIfTemplate(wrapper *queryWrapper, name string, source *structs.QuerySource) (*structs.PreparedQuery, error) {
	if !prepared_query.IsTemplate(wrapper.PreparedQuery) {
		return wrapper.PreparedQuery, nil
	}
	assert.That(source != nil, "a template render needs a query source")
	return wrapper.ct.Render(name, *source)
}

// PreparedQueryList gives all the prepared queries.
func (s *Store) PreparedQueryList(ws memdb.WatchSet) (uint64, structs.PreparedQueries, error) {
	tx := s.db.Txn(false)
	defer tx.Abort()

	idx := maxIndexTxn(tx, tablePreparedQueries)

	queries, err := tx.Get(tablePreparedQueries, "id")
	if err != nil {
		return 0, nil, fmt.Errorf("failed prepared query lookup: %w", err)
	}
	ws.Add(queries.WatchCh())

	var result structs.PreparedQueries
	for wrapped := queries.Next(); wrapped != nil; wrapped = queries.Next() {
		result = append(result, toPreparedQuery(wrapped))
	}
	return idx, result, nil
}
