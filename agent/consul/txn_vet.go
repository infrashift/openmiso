// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"errors"
	"fmt"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/acl/resolver"
	"github.com/infrashift/openmiso/agent/consul/state"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/lib/assert"
)

// txnPeerWriteMsg is the error message for a client write to data that a
// cluster peer owns. Only the peering stream of the server writes that data
// (CVE-2026-135251).
const txnPeerWriteMsg = "cannot write peer-imported data: only cluster peering writes it"

// txnOpFieldCount returns the number of operation fields that op sets.
func txnOpFieldCount(op *structs.TxnOp) int {
	assert.That(op != nil, "the operation must not be nil")
	fields := [...]bool{
		op.KV != nil,
		op.Node != nil,
		op.Service != nil,
		op.Check != nil,
		op.Session != nil,
		op.Intention != nil,
	}
	count := 0
	for _, set := range fields {
		if set {
			count++
		}
	}
	assert.That(count <= len(fields), "the count must not exceed the number of fields")
	return count
}

// vetTxnOpShape rejects an operation from a client that the state store must
// not apply. A client must set exactly one of KV, Node, Service, Check or
// Session. The Intention field is for the server only. The state store applied
// a client Intention operation without an ACL check, and a nil intention
// stopped each server (CVE-2026-135265).
func vetTxnOpShape(op *structs.TxnOp) error {
	if op == nil {
		return errors.New("no operation specified")
	}
	if op.Intention != nil {
		return errors.New("intention operations are internal to the server")
	}
	switch txnOpFieldCount(op) {
	case 0:
		return errors.New("no operation specified")
	case 1:
		return nil
	default:
		return errors.New("an operation must set exactly one of KV, Node, Service, Check or Session")
	}
}

// vetSessionTxnOp applies the ACL policy to a session operation. The check
// uses the node of the stored session, not the node in the request. A client
// can set any node in the request (CVE-2026-19016).
func vetSessionTxnOp(store *state.Store, op *structs.TxnSessionOp, authz resolver.Result) error {
	assert.That(store != nil, "the state store must be set")
	assert.That(op != nil, "the session operation must not be nil")
	if op.Verb != api.SessionDelete {
		return fmt.Errorf("unknown Session verb %q", op.Verb)
	}
	if op.Session.ID == "" {
		return errors.New("must provide the session ID")
	}

	var authzContext acl.AuthorizerContext
	op.Session.FillAuthzContext(&authzContext)

	_, existing, err := store.SessionGet(nil, op.Session.ID, &op.Session.EnterpriseMeta)
	if err != nil {
		return fmt.Errorf("session lookup failed: %w", err)
	}
	if existing == nil {
		return nil
	}
	return authz.ToAllowAuthorizer().SessionWriteAllowed(existing.Node, &authzContext)
}

// vetTxnPeerName rejects a client write to data that a cluster peer owns.
func vetTxnPeerName(peerName string) error {
	if peerName != structs.DefaultPeerKeyword {
		return errors.New(txnPeerWriteMsg)
	}
	return nil
}
