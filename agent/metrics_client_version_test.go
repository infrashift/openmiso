// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

// TestHTTPHandlers_AgentMetrics_ClientVersion_Prometheus checks that a client
// agent sets the version gauge. Before, only servers set it.
func TestHTTPHandlers_AgentMetrics_ClientVersion_Prometheus(t *testing.T) {
	skipIfShortTesting(t)
	// Do not use t.Parallel. The test changes the global metrics instance.

	hcl := `
		telemetry: {
			prometheus_retention_time: "5s"
			disable_hostname:          true
			metrics_prefix:            "client_version"
		}
		bootstrap: false
		server:    false
	`
	a := StartTestAgent(t, TestAgent{CUE: hcl})
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	retry.Run(t, func(r *retry.R) {
		respRec := httptest.NewRecorder()
		recordPromMetrics(t, a, respRec)
		body := respRec.Body.String()
		if !strings.Contains(body, "client_version_version{") {
			r.Fatalf("no version gauge in the metrics:\n%s", body)
		}
	})
}
