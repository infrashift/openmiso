// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// KVPair is one entry of the key/value store.
type KVPair struct {
	// Key is the name of the key. An API request puts it in the URL path.
	Key string

	// CreateIndex is the index at which the server made the entry. Only the
	// server sets this field.
	CreateIndex uint64

	// ModifyIndex is the index for the check-and-set operations. You can also
	// put it in the WaitIndex of the QueryOptions to make a query that waits
	// for a change.
	ModifyIndex uint64

	// LockIndex is the number of times that a session got the lock of the
	// key. Only the server sets this field.
	LockIndex uint64

	// Flags is a value that the user sets. Consul does not read the flags.
	// The application must examine them.
	Flags uint64

	// Value is the value of the key. It can be any data. The transport encodes
	// it as base64.
	Value []byte

	// Session is the ID of the session that holds the lock of the key. Each
	// other lock operation on this key must use the same session ID.
	Session string

	// Namespace is the namespace of the KVPair. Only Consul Enterprise has
	// namespaces.
	Namespace string `json:",omitempty"`

	// Partition is the admin partition of the KVPair. Only Consul Enterprise
	// has admin partitions.
	Partition string `json:",omitempty"`
}

// KVPairs is a list of KVPair entries.
type KVPairs []*KVPair

// KV gives access to the key/value endpoints.
type KV struct {
	c *Client
}

// KV returns a handle to the key/value endpoints.
func (c *Client) KV() *KV {
	return &KV{c}
}

// Get returns the entry of one key. If the key does not exist, the KVPair is
// nil and the error is nil.
func (k *KV) Get(key string, q *QueryOptions) (*KVPair, *QueryMeta, error) {
	resp, qm, err := k.getInternal(key, nil, q)
	if err != nil {
		return nil, nil, err
	}
	if resp == nil {
		return nil, qm, nil
	}
	defer closeResponseBody(resp)

	var entries []*KVPair
	if err := decodeBody(resp, &entries); err != nil {
		return nil, nil, err
	}
	if len(entries) > 0 {
		return entries[0], qm, nil
	}
	return nil, qm, nil
}

// List returns all the entries with the prefix.
func (k *KV) List(prefix string, q *QueryOptions) (KVPairs, *QueryMeta, error) {
	resp, qm, err := k.getInternal(prefix, map[string]string{"recurse": ""}, q)
	if err != nil {
		return nil, nil, err
	}
	if resp == nil {
		return nil, qm, nil
	}
	defer closeResponseBody(resp)

	var entries []*KVPair
	if err := decodeBody(resp, &entries); err != nil {
		return nil, nil, err
	}
	return entries, qm, nil
}

// Keys returns all the keys with the prefix. If separator is not empty, the
// server returns only the keys up to the first separator after the prefix.
func (k *KV) Keys(prefix, separator string, q *QueryOptions) ([]string, *QueryMeta, error) {
	params := map[string]string{"keys": ""}
	if separator != "" {
		params["separator"] = separator
	}
	resp, qm, err := k.getInternal(prefix, params, q)
	if err != nil {
		return nil, nil, err
	}
	if resp == nil {
		return nil, qm, nil
	}
	defer closeResponseBody(resp)

	var entries []string
	if err := decodeBody(resp, &entries); err != nil {
		return nil, nil, err
	}
	return entries, qm, nil
}

// getInternal sends a GET request for key with the query parameters params.
// For a 404 response, it closes the body and returns a nil response. Else,
// the caller must close the body of the response.
func (k *KV) getInternal(key string, params map[string]string, q *QueryOptions) (*http.Response, *QueryMeta, error) {
	r := k.c.newRequest(http.MethodGet, "/v1/kv/"+strings.TrimPrefix(key, "/"))
	r.setQueryOptions(q)
	for param, val := range params {
		r.params.Set(param, val)
	}
	rtt, resp, err := k.c.doRequest(r)
	if err != nil {
		return nil, nil, err
	}

	if err := requireHTTPCodes(resp, http.StatusOK, http.StatusNotFound); err != nil {
		return nil, nil, err
	}

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	if resp.StatusCode == http.StatusNotFound {
		closeResponseBody(resp)
		return nil, qm, nil
	}

	return resp, qm, nil
}

// Put writes the value of a key. It uses only the Key, Flags and Value of p.
func (k *KV) Put(p *KVPair, q *WriteOptions) (*WriteMeta, error) {
	_, wm, err := k.put(p.Key, flagParams(p, 0), p.Value, q)
	return wm, err
}

// CAS is a check-and-set operation. It uses only the Key, ModifyIndex, Flags
// and Value of p. It returns true if the write succeeded, and false if the
// index did not agree.
func (k *KV) CAS(p *KVPair, q *WriteOptions) (bool, *WriteMeta, error) {
	params := flagParams(p, 1)
	params[string(KVCAS)] = strconv.FormatUint(p.ModifyIndex, 10)
	return k.put(p.Key, params, p.Value, q)
}

// `Acquire` tries to get the lock of a key for a session. It uses only the
// Key, Flags, Value and Session of p. It returns true if the session got the
// lock, and false if not.
//
//nolint:revive // exported: STE does not permit the public name, so it is in backticks (ADR-0023).
func (k *KV) Acquire(p *KVPair, q *WriteOptions) (bool, *WriteMeta, error) {
	params := flagParams(p, 1)
	params["acquire"] = p.Session
	return k.put(p.Key, params, p.Value, q)
}

// Release releases the lock of a key that the session holds. It uses only
// the Key, Flags, Value and Session of p. It returns true if the operation
// succeeded, and false if not.
func (k *KV) Release(p *KVPair, q *WriteOptions) (bool, *WriteMeta, error) {
	params := flagParams(p, 1)
	params["release"] = p.Session
	return k.put(p.Key, params, p.Value, q)
}

// flagParams returns the query parameters with the flags of p. The map has
// space for `extra` more parameters.
func flagParams(p *KVPair, extra int) map[string]string {
	params := make(map[string]string, 1+extra)
	if p.Flags != 0 {
		params["flags"] = strconv.FormatUint(p.Flags, 10)
	}
	return params
}

// put sends a PUT request with body for key. It returns true if the response
// body has `true`.
func (k *KV) put(key string, params map[string]string, body []byte, q *WriteOptions) (bool, *WriteMeta, error) {
	if strings.HasPrefix(key, "/") {
		return false, nil, fmt.Errorf("invalid key. Key must not begin with a '/': %s", key)
	}

	r := k.c.newRequest(http.MethodPut, "/v1/kv/"+key)
	r.setWriteOptions(q)
	for param, val := range params {
		r.params.Set(param, val)
	}
	r.body = bytes.NewReader(body)
	r.header.Set("Content-Type", "application/octet-stream")
	return k.doBoolRequest(r)
}

// Delete deletes one key.
func (k *KV) Delete(key string, w *WriteOptions) (*WriteMeta, error) {
	_, qm, err := k.deleteInternal(key, nil, w)
	return qm, err
}

// DeleteCAS is a check-and-set delete operation. It uses only the Key and
// ModifyIndex of p. It returns true if the delete succeeded, and false if
// the index did not agree.
func (k *KV) DeleteCAS(p *KVPair, q *WriteOptions) (bool, *WriteMeta, error) {
	params := map[string]string{
		string(KVCAS): strconv.FormatUint(p.ModifyIndex, 10),
	}
	return k.deleteInternal(p.Key, params, q)
}

// DeleteTree deletes all the keys with the prefix.
func (k *KV) DeleteTree(prefix string, w *WriteOptions) (*WriteMeta, error) {
	_, qm, err := k.deleteInternal(prefix, map[string]string{"recurse": ""}, w)
	return qm, err
}

// deleteInternal sends a DELETE request for key with the query parameters
// params. It returns true if the response body has `true`.
func (k *KV) deleteInternal(key string, params map[string]string, q *WriteOptions) (bool, *WriteMeta, error) {
	r := k.c.newRequest(http.MethodDelete, "/v1/kv/"+strings.TrimPrefix(key, "/"))
	r.setWriteOptions(q)
	for param, val := range params {
		r.params.Set(param, val)
	}
	return k.doBoolRequest(r)
}

// doBoolRequest sends r and returns true if the response body has `true`.
func (k *KV) doBoolRequest(r *request) (bool, *WriteMeta, error) {
	rtt, resp, err := k.c.doRequest(r)
	if err != nil {
		return false, nil, err
	}
	defer closeResponseBody(resp)
	if err := requireOK(resp); err != nil {
		return false, nil, err
	}

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, resp.Body); err != nil {
		return false, nil, fmt.Errorf("Failed to read response: %w", err) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}
	res := strings.Contains(buf.String(), "true")

	wm := &WriteMeta{RequestTime: rtt}
	return res, wm, nil
}

// Txn runs a transaction of key/value operations. It is an old method. Use
// the Txn type, which permits more types of operations.
func (k *KV) Txn(txn KVTxnOps, q *QueryOptions) (bool, *KVTxnResponse, *QueryMeta, error) {
	ops := make(TxnOps, 0, len(txn))
	for _, op := range txn {
		ops = append(ops, &TxnOp{KV: op})
	}

	respOk, txnResp, qm, err := k.c.txn(ops, q)
	if err != nil {
		return false, nil, nil, err
	}

	// Change the results from the internal format.
	kvResp := KVTxnResponse{
		Errors: txnResp.Errors,
	}
	for _, result := range txnResp.Results {
		kvResp.Results = append(kvResp.Results, result.KV)
	}
	return respOk, &kvResp, qm, nil
}
