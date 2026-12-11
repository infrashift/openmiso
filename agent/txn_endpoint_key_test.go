// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/api"
)

func TestVetTxnKVKeys(t *testing.T) {
	t.Parallel()

	ok := api.TxnOps{
		{KV: &api.KVTxnOp{Verb: api.KVGetTree, Key: ""}},
		{KV: &api.KVTxnOp{Verb: api.KVDeleteTree, Key: ""}},
		{KV: &api.KVTxnOp{Verb: api.KVGet, Key: "a"}},
		{Node: &api.NodeTxnOp{Verb: api.NodeGet}},
	}
	require.NoError(t, vetTxnKVKeys(ok))

	for _, verb := range []api.KVOp{api.KVSet, api.KVGet, api.KVCheckIndex, api.KVCheckNotExists, api.KVDelete} {
		err := vetTxnKVKeys(api.TxnOps{{KV: &api.KVTxnOp{Verb: verb}}})
		require.True(t, isHTTPBadRequest(err), "verb %s: %v", verb, err)
	}
}

// TestTxnEndpoint_KV_MissingKey checks that the HTTP endpoint rejects a KV
// operation without a key, as the KV endpoint does.
func TestTxnEndpoint_KV_MissingKey(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, "")
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	body := `[{"KV": {"Verb": "check-not-exists", "Key": ""}}]`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "/v1/txn", bytes.NewBufferString(body))
	require.NoError(t, err)
	_, err = a.srv.Txn(httptest.NewRecorder(), req)
	require.True(t, isHTTPBadRequest(err), "got %v", err)
	require.True(t, strings.Contains(err.Error(), "Missing key name"), err.Error())
}
