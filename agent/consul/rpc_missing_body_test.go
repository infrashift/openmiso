// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/structs"
)

// TestRPC_MissingBody checks that a request without its body gives an error.
// A panic in an RPC handler stops the server.
func TestRPC_MissingBody(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	f := newIsolationFixture(t)
	write := structs.WriteRequest{Token: f.root}
	for name, tc := range map[string]struct {
		method string
		args   any
	}{
		"intention match":         {"Intention.Match", &structs.IntentionQueryRequest{Datacenter: "dc1"}},
		"intention check":         {"Intention.Check", &structs.IntentionQueryRequest{Datacenter: "dc1"}},
		"intention get":           {"Intention.Get", &structs.IntentionQueryRequest{Datacenter: "dc1"}},
		"intention create":        {"Intention.Apply", &structs.IntentionRequest{Datacenter: "dc1", Op: structs.IntentionOpCreate, WriteRequest: write}},
		"intention upsert":        {"Intention.Apply", &structs.IntentionRequest{Datacenter: "dc1", Op: structs.IntentionOpUpsert, WriteRequest: write}},
		"intention delete":        {"Intention.Apply", &structs.IntentionRequest{Datacenter: "dc1", Op: structs.IntentionOpDelete, WriteRequest: write}},
		"config entry upsert":     {"ConfigEntry.Apply", &structs.ConfigEntryRequest{Datacenter: "dc1", Op: structs.ConfigEntryUpsert, WriteRequest: write}},
		"config entry delete":     {"ConfigEntry.Delete", &structs.ConfigEntryRequest{Datacenter: "dc1", WriteRequest: write}},
		"coordinate update":       {"Coordinate.Update", &structs.CoordinateUpdateRequest{Datacenter: "dc1", Node: "n", WriteRequest: write}},
		"login":                   {"ACL.Login", &structs.ACLLoginRequest{Datacenter: "dc1"}},
		"ca configuration":        {"ConnectCA.ConfigurationSet", &structs.CARequest{Datacenter: "dc1", WriteRequest: write}},
		"federation state upsert": {"FederationState.Apply", &structs.FederationStateRequest{Datacenter: "dc1", Op: structs.FederationStateUpsert, WriteRequest: write}},
		"prepared query create":   {"PreparedQuery.Apply", &structs.PreparedQueryRequest{Datacenter: "dc1", Op: structs.PreparedQueryCreate, WriteRequest: write}},
		"prepared query update":   {"PreparedQuery.Apply", &structs.PreparedQueryRequest{Datacenter: "dc1", Op: structs.PreparedQueryUpdate, WriteRequest: write}},
		"prepared query delete":   {"PreparedQuery.Apply", &structs.PreparedQueryRequest{Datacenter: "dc1", Op: structs.PreparedQueryDelete, WriteRequest: write}},
	} {
		t.Run(name, func(t *testing.T) {
			err := f.call(tc.method, tc.args, &struct{}{})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "panic")
		})
	}
}
