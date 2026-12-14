// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package xds

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/envoyextensions/xdscommon"
	"github.com/infrashift/openmiso/logging"
	"github.com/infrashift/openmiso/sdk/testutil"
)

// TestEnsureChildResend_PendingUpdate checks that the server sends the child
// again after a parent update, also when the child has an un-ACKed update. Before,
// the ACK of that update recorded the version, and the server did not send
// the child again.
func TestEnsureChildResend_PendingUpdate(t *testing.T) {
	t.Parallel()

	g := NewResourceGenerator(t.Context(), logging.ToSlog(testutil.Logger(t)), nil, false)
	newTypes := func() (*xDSDeltaType, *xDSDeltaType) {
		endpoints := newDeltaType(g, nil, xdscommon.EndpointType, nil)
		endpoints.registered = true
		endpoints.subscriptions["db"] = struct{}{}
		clusters := newDeltaType(g, nil, xdscommon.ClusterType, nil)
		clusters.wildcard = true
		clusters.deltaChild = &xDSDeltaChild{childType: endpoints, childrenNames: make(map[string][]string)}
		return clusters, endpoints
	}

	t.Run("acked child with a newer pending update", func(t *testing.T) {
		clusters, endpoints := newTypes()
		endpoints.resourceVersions["db"] = "v1"
		endpoints.pendingUpdates["n2"] = map[string]PendingUpdate{"db": {Version: "v2"}}

		clusters.ensureChildResend("db", "db")
		endpoints.ack("n2")

		require.Equal(t, "", endpoints.resourceVersions["db"], "the server must send the child again")
	})

	t.Run("child with only a pending update", func(t *testing.T) {
		clusters, endpoints := newTypes()
		endpoints.pendingUpdates["n1"] = map[string]PendingUpdate{"db": {Version: "v1"}}

		clusters.ensureChildResend("db", "db")
		endpoints.ack("n1")

		_, ok := endpoints.resourceVersions["db"]
		require.False(t, ok, "the server must send the child again")
	})

	t.Run("acked child", func(t *testing.T) {
		clusters, endpoints := newTypes()
		endpoints.resourceVersions["db"] = "v1"

		clusters.ensureChildResend("db", "db")
		require.Equal(t, "", endpoints.resourceVersions["db"])
	})
}
