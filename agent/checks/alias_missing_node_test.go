// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package checks

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestCheckAlias_ServiceExistsOnMissingNode checks that the alias check does
// not panic when the node of the service does not exist. The catalog then
// returns no NodeServices.
func TestCheckAlias_ServiceExistsOnMissingNode(t *testing.T) {
	t.Parallel()

	rpc := &mockRPC{}
	rpc.AddReply("Catalog.NodeServices", structs.IndexedNodeServices{})
	chk := &CheckAlias{
		Node:      "missing",
		ServiceID: structs.ServiceID{ID: "web"},
		RPC:       rpc,
	}

	exists, err := chk.checkServiceExistsOnRemoteServer(&chk.ServiceID)
	require.NoError(t, err)
	require.False(t, exists)
}
