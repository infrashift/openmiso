// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	memdb "github.com/hashicorp/go-memdb"

	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
)

// aclChangeUnsubscribeEvent gives one close event for the subscriptions of
// the tokens that the changes affect. The publisher does not send these
// events to a subscriber.
func aclChangeUnsubscribeEvent(tx ReadTxn, changes Changes) ([]stream.Event, error) {
	var secretIDs []string
	for _, change := range changes.Changes {
		ids, err := aclChangeSecretIDs(tx, change)
		if err != nil {
			return nil, err
		}
		secretIDs = append(secretIDs, ids...)
	}
	// The list can have the same secret ID more than one time. The close
	// event accepts that.
	return []stream.Event{stream.NewCloseSubscriptionEvent(secretIDs)}, nil
}

// aclChangeSecretIDs gives the secret IDs of the tokens that one change of
// an ACL table affects.
func aclChangeSecretIDs(tx ReadTxn, change memdb.Change) ([]string, error) {
	switch change.Table {
	case tableACLTokens:
		return []string{asType[*structs.ACLToken](changeObject(change)).SecretID}, nil
	case tableACLRoles:
		role := asType[*structs.ACLRole](changeObject(change))
		tokens, err := aclTokenListByRole(tx, role.ID, &role.EnterpriseMeta)
		if err != nil {
			return nil, err
		}
		return appendSecretIDsFromTokenIterator(nil, tokens), nil
	case tableACLPolicies:
		return aclPolicySecretIDs(tx, asType[*structs.ACLPolicy](changeObject(change)))
	}
	return nil, nil
}

// aclPolicySecretIDs gives the secret IDs of the tokens that link to the
// policy directly or through a role.
func aclPolicySecretIDs(tx ReadTxn, policy *structs.ACLPolicy) ([]string, error) {
	tokens, err := aclTokenListByPolicy(tx, policy.ID, &policy.EnterpriseMeta)
	if err != nil {
		return nil, err
	}
	secretIDs := appendSecretIDsFromTokenIterator(nil, tokens)

	q := Query{Value: policy.ID, EnterpriseMeta: policy.EnterpriseMeta}
	roles, err := tx.Get(tableACLRoles, indexPolicies, q)
	if err != nil {
		return nil, err
	}
	for raw := roles.Next(); raw != nil; raw = roles.Next() {
		role := asType[*structs.ACLRole](raw)
		tokens, err := aclTokenListByRole(tx, role.ID, &policy.EnterpriseMeta)
		if err != nil {
			return nil, err
		}
		secretIDs = appendSecretIDsFromTokenIterator(secretIDs, tokens)
	}
	return secretIDs, nil
}

// changeObject gives the object before the change for a delete. Else it
// gives the object after the change.
func changeObject(change memdb.Change) interface{} {
	if change.Deleted() {
		return change.Before
	}
	return change.After
}

// appendSecretIDsFromTokenIterator adds the secret ID of each token of the
// iterator to seq.
func appendSecretIDsFromTokenIterator(seq []string, tokens memdb.ResultIterator) []string {
	for raw := tokens.Next(); raw != nil; raw = tokens.Next() {
		seq = append(seq, asType[*structs.ACLToken](raw).SecretID)
	}
	return seq
}
