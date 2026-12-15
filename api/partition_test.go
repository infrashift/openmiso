// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPartition_UnmarshalJSON(t *testing.T) {
	t.Parallel()
	var snake Partition
	require.NoError(t, json.Unmarshal([]byte(`{"Name":"p1","disable_gossip":true,"deleted_at":"2026-12-15T10:00:00Z"}`), &snake))
	require.True(t, snake.DisableGossip)
	require.NotNil(t, snake.DeletedAt)

	var camel Partition
	require.NoError(t, json.Unmarshal([]byte(`{"Name":"p1","DisableGossip":true}`), &camel))
	require.True(t, camel.DisableGossip)
	require.Nil(t, camel.DeletedAt)

	out, err := json.Marshal(&camel)
	require.NoError(t, err)
	require.JSONEq(t, `{"Name":"p1","DisableGossip":true}`, string(out))
}
