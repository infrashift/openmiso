// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
)

const admissionTestRules = `
key_prefix: "app/": {
	policy: "write"
	admission: constraint: """
		if key =~ "/port$" {value: =~"^[0-9]+$"}
		"""
}
key: advice: {policy: "write", admission: {constraint: "value: =~\"^ok$\"", enforcement: "advisory"}}
session_prefix: "": policy: "write"
`

// TestKVS_Admission checks the admission policy of a key rule for each operation
// that stores a value (ADR-0030).
func TestKVS_Admission(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	_, srv, codec := testACLServerWithConfig(t, nil, false)
	waitForLeaderEstablishment(t, srv)
	secret := func(rules string) string {
		token, err := upsertTestTokenWithPolicyRules(codec, TestDefaultInitialManagementToken, "dc1", rules)
		require.NoError(t, err)
		return token.SecretID
	}
	writer := structs.WriteRequest{Token: secret(admissionTestRules)}
	var log bytes.Buffer
	kvs := &KVS{srv: srv, logger: slog.New(slog.NewTextHandler(&log, nil))}
	txn := &Txn{srv: srv, logger: srv.logger}

	entry := func(key, value string) structs.DirEntry {
		return structs.DirEntry{Key: key, Value: []byte(value)}
	}
	apply := func(op api.KVOp, e *structs.DirEntry) error {
		var ok bool
		return kvs.Apply(&structs.KVSRequest{Datacenter: "dc1", Op: op, DirEnt: *e, WriteRequest: writer}, &ok)
	}
	stored := func(key string) string {
		_, e, err := srv.fsm.State().KVSGet(nil, key, nil)
		require.NoError(t, err)
		if e == nil {
			return ""
		}
		return string(e.Value)
	}

	good, bad := entry("app/port", "80"), entry("app/port", "hunter2")
	require.NoError(t, apply(api.KVSet, &good))
	for _, op := range []api.KVOp{api.KVSet, api.KVCAS, api.KVLock, api.KVUnlock} {
		err := apply(op, &bad)
		require.ErrorContains(t, err, `Permission denied: the admission policy refused the write to the key "app/port": the field "value"`, op)
		require.NotContains(t, err.Error(), "hunter2")
		require.Equal(t, "80", stored("app/port"), op)
	}

	ops := structs.TxnOps{
		{KV: &structs.TxnKVOp{Verb: api.KVSet, DirEnt: entry("app/other", "text")}},
		{KV: &structs.TxnKVOp{Verb: api.KVSet, DirEnt: bad}},
	}
	var reply structs.TxnResponse
	require.NoError(t, txn.Apply(&structs.TxnRequest{Datacenter: "dc1", Ops: ops, WriteRequest: writer}, &reply))
	require.Len(t, reply.Errors, 1)
	require.Equal(t, 1, reply.Errors[0].OpIndex)
	require.Contains(t, reply.Errors[0].What, "admission policy")
	require.Empty(t, stored("app/other"), "a transaction writes all or nothing")

	advice := entry("advice", "hunter2")
	require.NoError(t, apply(api.KVSet, &advice))
	require.Equal(t, "hunter2", stored("advice"))
	require.Contains(t, log.String(), "advisory admission policy")
	require.NotContains(t, log.String(), "hunter2", "the log has the value")

	require.NoError(t, apply(api.KVDelete, &structs.DirEntry{Key: "app/port"}))
	require.Empty(t, stored("app/port"))

	// A management token has no key rule, so it has no admission policy.
	writer = structs.WriteRequest{}
	writer.SetTokenSecret(TestDefaultInitialManagementToken)
	require.NoError(t, apply(api.KVSet, &bad))
	require.Equal(t, "hunter2", stored("app/port"))
}

// TestKVS_Admission_PolicySet checks that the server refuses an ACL policy with
// an incorrect constraint.
func TestKVS_Admission_PolicySet(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	_, srv, codec := testACLServerWithConfig(t, nil, false)
	waitForLeaderEstablishment(t, srv)
	start := time.Now()
	_, err := upsertTestPolicyWithRules(codec, TestDefaultInitialManagementToken, "dc1",
		`key: a: {policy: "write", admission: constraint: "for x in [1] {value: \"a\"}"}`)
	require.ErrorContains(t, err, "a constraint cannot use this part of CUE")
	require.Less(t, time.Since(start), 10*time.Second)
}
