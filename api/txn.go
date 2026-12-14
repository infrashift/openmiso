// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
)

// Txn gives access to the transaction endpoint.
type Txn struct {
	c *Client
}

// Txn returns a handle to the transaction endpoint.
func (c *Client) Txn() *Txn {
	return &Txn{c}
}

// TxnOp is one operation of a transaction, in the format that the server
// reads. Set only one of the fields.
type TxnOp struct {
	KV      *KVTxnOp
	Node    *NodeTxnOp
	Service *ServiceTxnOp
	Check   *CheckTxnOp
}

// TxnOps is a list of transaction operations.
type TxnOps []*TxnOp

// TxnResult is the result of one operation, in the format that the server
// sends.
type TxnResult struct {
	KV      *KVPair
	Node    *Node
	Service *CatalogService
	Check   *HealthCheck
}

// TxnResults is a list of TxnResult objects.
type TxnResults []*TxnResult

// TxnError is the error of one operation of a transaction.
type TxnError struct {
	OpIndex int
	What    string
}

// TxnErrors is a list of TxnError objects.
type TxnErrors []*TxnError

// TxnResponse is the response of a transaction, in the format that the
// server sends.
type TxnResponse struct {
	Results TxnResults
	Errors  TxnErrors
}

// KVOp is the verb of a key/value operation in a transaction.
type KVOp string

// The verbs of a key/value operation.
const (
	KVSet            KVOp = "set"
	KVDelete         KVOp = "delete"
	KVDeleteCAS      KVOp = "delete-cas"
	KVDeleteTree     KVOp = "delete-tree"
	KVCAS            KVOp = "cas"
	KVLock           KVOp = "lock"
	KVUnlock         KVOp = "unlock"
	KVGet            KVOp = "get"
	KVGetOrEmpty     KVOp = "get-or-empty"
	KVGetTree        KVOp = "get-tree"
	KVCheckSession   KVOp = "check-session"
	KVCheckIndex     KVOp = "check-index"
	KVCheckNotExists KVOp = "check-not-exists"
)

// KVTxnOp is one key/value operation of a transaction.
type KVTxnOp struct {
	Verb      KVOp
	Key       string
	Value     []byte
	Flags     uint64
	Index     uint64
	Session   string
	Namespace string `json:",omitempty"`
	Partition string `json:",omitempty"`
}

// KVTxnOps is a list of key/value operations for one transaction.
type KVTxnOps []*KVTxnOp

// KVTxnResponse is the result of a key/value transaction.
type KVTxnResponse struct {
	Results []*KVPair
	Errors  TxnErrors
}

// SessionOp is the verb of a session operation in a transaction.
type SessionOp string

// The verbs of a session operation.
const (
	SessionDelete SessionOp = "delete"
)

// SessionTxnOp is one session operation of a transaction.
type SessionTxnOp struct {
	Verb    SessionOp
	Session Session
}

// NodeOp is the verb of a node operation in a transaction.
type NodeOp string

// The verbs of a node operation.
const (
	NodeGet       NodeOp = "get"
	NodeSet       NodeOp = "set"
	NodeCAS       NodeOp = "cas"
	NodeDelete    NodeOp = "delete"
	NodeDeleteCAS NodeOp = "delete-cas"
)

// NodeTxnOp is one node operation of a transaction.
type NodeTxnOp struct {
	Verb NodeOp
	Node Node
}

// ServiceOp is the verb of a service operation in a transaction.
type ServiceOp string

// The verbs of a service operation.
const (
	ServiceGet       ServiceOp = "get"
	ServiceSet       ServiceOp = "set"
	ServiceCAS       ServiceOp = "cas"
	ServiceDelete    ServiceOp = "delete"
	ServiceDeleteCAS ServiceOp = "delete-cas"
)

// ServiceTxnOp is one service operation of a transaction.
type ServiceTxnOp struct {
	Verb    ServiceOp
	Node    string
	Service AgentService
}

// CheckOp is the verb of a check operation in a transaction.
type CheckOp string

// The verbs of a check operation.
const (
	CheckGet       CheckOp = "get"
	CheckSet       CheckOp = "set"
	CheckCAS       CheckOp = "cas"
	CheckDelete    CheckOp = "delete"
	CheckDeleteCAS CheckOp = "delete-cas"
)

// CheckTxnOp is one check operation of a transaction.
type CheckTxnOp struct {
	Verb  CheckOp
	Check HealthCheck
}

// Txn applies a list of operations in one atomic transaction. If one
// operation fails, the server applies none of the changes.
//
// The JSON encoder encodes the byte slice values in base64. Each TxnOp sets
// one of its fields to give the operation.
//
// The function takes QueryOptions and returns QueryMeta, but a transaction
// can write. If the transaction only reads, the server uses a fast path that
// supports the consistency settings, but not a `blocking` query. If the
// transaction writes, the server always sends it through Raft and ignores
// the consistency settings.
//
// An example:
//
//	ops := TxnOps{
//		&TxnOp{
//			KV: &KVTxnOp{
//				Verb:    KVLock,
//				Key:     "test/lock",
//				Session: "adf4238a-882b-9ddc-4a9d-5b6758e4159e",
//				Value:   []byte("hello"),
//			},
//		},
//		&TxnOp{
//			KV: &KVTxnOp{
//				Verb: KVGet,
//				Key:  "another/key",
//			},
//		},
//		&TxnOp{
//			Check: &CheckTxnOp{
//				Verb: CheckSet,
//				Check: HealthCheck{
//					Node:    "foo",
//					CheckID: "redis:a",
//					Name:    "Redis Health Check",
//					Status:  "passing",
//				},
//			},
//		},
//	}
//	ok, response, _, err := client.Txn().Txn(ops, nil)
//
// If the request fails, Txn returns an error. If not, ok is true when the
// transaction succeeded, and false when the server rolled it back. The
// Results of the response have one entry for each operation. A deleted key
// has a nil entry. The Value of a key is nil, except for a KVGet operation.
// After a roll back, the Errors of the response give the index of the
// failed operation and an error message.
func (t *Txn) Txn(txn TxnOps, q *QueryOptions) (bool, *TxnResponse, *QueryMeta, error) {
	return t.c.txn(txn, q)
}

// txn sends the transaction txn. Both a 200 response and a 409 response
// contain a TxnResponse. Only the 200 response is a success.
func (c *Client) txn(txn TxnOps, q *QueryOptions) (bool, *TxnResponse, *QueryMeta, error) {
	r := c.newRequest(http.MethodPut, "/v1/txn")
	r.setQueryOptions(q)

	r.obj = txn
	rtt, resp, err := c.doRequest(r)
	if err != nil {
		return false, nil, nil, err
	}
	defer closeResponseBody(resp)

	qm := &QueryMeta{}
	parseQueryMeta(resp, qm)
	qm.RequestTime = rtt

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict {
		var txnResp TxnResponse
		if err := decodeBody(resp, &txnResp); err != nil {
			return false, nil, nil, err
		}

		return resp.StatusCode == http.StatusOK, &txnResp, qm, nil
	}

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, resp.Body); err != nil {
		return false, nil, nil, fmt.Errorf("Failed to read response: %w", err) //nolint:staticcheck // ST1005: the public API keeps the Consul error text (ADR-0023).
	}
	return false, nil, nil, fmt.Errorf("failed request: %s", buf.String())
}
