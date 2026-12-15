// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/infrashift/openmiso/agent/structs"
	"github.com/stretchr/testify/require"
)

func TestCE_IntentionsCreate_failure(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()

	a := NewTestAgent(t, "")
	defer a.Shutdown()

	doCreate := func(t *testing.T, srcNS, dstNS string) {
		t.Helper()
		args := structs.TestIntention(t)
		args.SourceNS = srcNS
		args.SourceName = "*"
		args.DestinationNS = dstNS
		args.DestinationName = "*"
		req, _ := http.NewRequest("POST", "/v1/connect/intentions", jsonReader(args))
		resp := httptest.NewRecorder()
		_, err := a.srv.IntentionCreate(resp, req)
		require.Error(t, err)
	}

	t.Run("wildcard source namespace", func(t *testing.T) {
		// An intention from each namespace is valid (ADR-0024).
		args := structs.TestIntention(t)
		args.SourceNS = "*"
		args.SourceName = "*"
		args.DestinationNS = "default"
		args.DestinationName = "*"
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/connect/intentions", jsonReader(args))
		_, err := a.srv.IntentionCreate(httptest.NewRecorder(), req)
		require.NoError(t, err)
	})
	t.Run("wildcard destination namespace", func(t *testing.T) {
		doCreate(t, "default", "*")
	})
	t.Run("wildcard source and destination namespaces", func(t *testing.T) {
		doCreate(t, "*", "*")
	})
	t.Run("source namespace that does not exist", func(t *testing.T) {
		// A source can name a namespace that does not exist yet, as it can
		// name a service that does not exist yet (ADR-0024).
		args := structs.TestIntention(t)
		args.SourceNS = "foo"
		args.SourceName = "*"
		args.DestinationNS = "default"
		args.DestinationName = "api"
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/connect/intentions", jsonReader(args))
		_, err := a.srv.IntentionCreate(httptest.NewRecorder(), req)
		require.NoError(t, err)
	})
	t.Run("non-default destination namespace", func(t *testing.T) {
		doCreate(t, "default", "foo")
	})
}
