// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul/stream"
	"github.com/infrashift/openmiso/agent/structs"
	"github.com/infrashift/openmiso/lib/assert"
	"github.com/infrashift/openmiso/proto/private/pbsubscribe"
)

// EventTopicCARoots is the stream topic of the active CA roots. The store
// publishes an event when the list of roots changes. Each payload has the
// full list.
//
// subscribe.proto defines the other topics. The Subscribe endpoint does not
// give this topic.
const EventTopicCARoots stream.StringTopic = "CARoots"

// EventPayloadCARoots is the payload of a CA roots event.
type EventPayloadCARoots struct {
	CARoots structs.CARoots
}

// Subject gives stream.SubjectNone. The topic has one subject only.
func (e EventPayloadCARoots) Subject() stream.Subject { return stream.SubjectNone }

// HasReadPermission reports whether the authorizer has service:write on a
// service in a partition and a namespace.
func (e EventPayloadCARoots) HasReadPermission(authz acl.Authorizer) bool {
	var authzContext acl.AuthorizerContext
	structs.WildcardEnterpriseMetaInPartition(structs.WildcardSpecifier).
		FillAuthzContext(&authzContext)

	return authz.ServiceWriteAny(&authzContext) == acl.Allow
}

// ToSubscriptionEvent is not available. The Subscribe endpoint does not give
// this topic, so no code calls it.
func (e EventPayloadCARoots) ToSubscriptionEvent(_ uint64) *pbsubscribe.Event {
	assert.That(false, "EventPayloadCARoots has no subscription event")
	return nil
}

// caRootsChangeEvents gives an event on EventTopicCARoots when the changes
// include the CA roots table.
func caRootsChangeEvents(tx ReadTxn, changes Changes) ([]stream.Event, error) {
	var rootsChanged bool
	for _, c := range changes.Changes {
		if c.Table == tableConnectCARoots {
			rootsChanged = true
			break
		}
	}
	if !rootsChanged {
		return nil, nil
	}

	_, roots, err := caRootsTxn(tx, nil)
	if err != nil {
		return nil, err
	}

	return []stream.Event{
		{
			Topic:   EventTopicCARoots,
			Index:   changes.Index,
			Payload: EventPayloadCARoots{CARoots: roots},
		},
	}, nil
}

// CARootsSnapshot is a stream.SnapshotFunc. It gives the active CA roots.
func (s *Store) CARootsSnapshot(_ stream.SubscribeRequest, buf stream.SnapshotAppender) (uint64, error) {
	tx := s.db.ReadTxn()
	defer tx.Abort()

	idx, roots, err := caRootsTxn(tx, nil)
	if err != nil {
		return 0, err
	}

	buf.Append([]stream.Event{
		{
			Topic:   EventTopicCARoots,
			Index:   idx,
			Payload: EventPayloadCARoots{CARoots: roots},
		},
	})
	return idx, nil
}
