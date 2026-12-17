// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/config"
	"github.com/infrashift/openmiso/agent/token"
	"github.com/infrashift/openmiso/lib"
	"github.com/infrashift/openmiso/logging"
)

// TestHTTPHandlers_AgentMetrics_NaN checks that a gauge without a value does not
// stop the JSON output of the metrics.
func TestHTTPHandlers_AgentMetrics_NaN(t *testing.T) {
	for path, interval := range map[string]time.Duration{
		"/v1/agent/metrics":        time.Minute,
		"/v1/agent/metrics/stream": 50 * time.Millisecond,
	} {
		t.Run(path, func(t *testing.T) {
			sink := metrics.NewInmemSink(interval, time.Hour)
			sink.SetGauge([]string{"none"}, float32(math.NaN()))
			sink.SetPrecisionGauge([]string{"none"}, math.NaN())
			sink.SetGauge([]string{"number"}, 12)
			sink.SetPrecisionGauge([]string{"number"}, 13)
			deps := BaseDeps{}
			deps.Tokens = new(token.Store)
			deps.MetricsConfig = &lib.MetricsConfig{Handler: sink}
			agent := &Agent{
				baseDeps: deps,
				delegate: fakeResolveTokenDelegate{authorizer: acl.ManageAll()},
				tokens:   deps.Tokens,
				logger:   logging.NewStderr(),
			}
			agent.configPtr.Store(&config.RuntimeConfig{NodeName: "the-node"})
			h := HTTPHandlers{denylist: NewDenylist(nil), agent: agent}

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			go func() { // This starts the next interval, so the stream ends the first.
				<-time.After(2 * 50 * time.Millisecond)
				sink.SetGauge([]string{"number"}, 12)
			}()
			resp := httptest.NewRecorder()
			h.handler().ServeHTTP(resp, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())

			var summary metrics.MetricsSummary
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&summary))
			labels := map[string]string{}
			require.Equal(t, []metrics.GaugeValue{{Name: "number", Value: 12, DisplayLabels: labels}}, summary.Gauges)
			require.Equal(t, []metrics.PrecisionGaugeValue{{Name: "number", Value: 13, DisplayLabels: labels}}, summary.PrecisionGauges)
		})
	}
}
