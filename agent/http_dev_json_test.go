// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/agent/config"
)

// TestHTTPHandlers_MarshalJSON_DevMode checks that a dev agent gives compact
// JSON, and indented JSON only for the pretty query parameter.
func TestHTTPHandlers_MarshalJSON_DevMode(t *testing.T) {
	t.Parallel()

	a := &Agent{}
	a.configPtr.Store(&config.RuntimeConfig{DevMode: true})
	s := &HTTPHandlers{agent: a}
	obj := map[string]int{"a": 1}

	buf, err := s.marshalJSON(httptest.NewRequestWithContext(context.Background(), "GET", "/v1/agent/self", http.NoBody), obj)
	require.NoError(t, err)
	require.Equal(t, `{"a":1}`, string(buf))

	buf, err = s.marshalJSON(httptest.NewRequestWithContext(context.Background(), "GET", "/v1/agent/self?pretty", http.NoBody), obj)
	require.NoError(t, err)
	require.Equal(t, "{\n    \"a\": 1\n}\n", string(buf))
}
