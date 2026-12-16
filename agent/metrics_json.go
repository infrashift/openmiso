// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"math"

	"github.com/hashicorp/go-metrics"
)

// withoutEmptyGauges returns the metrics summary without the gauges that have no
// value now. Such a gauge is NaN, for example the expiry date of a certificate that
// the agent does not have. JSON has no NaN, so one such gauge stops the encoder.
func withoutEmptyGauges(summary interface{}) interface{} {
	s, ok := summary.(metrics.MetricsSummary)
	if !ok {
		return summary
	}
	gauges := make([]metrics.GaugeValue, 0, len(s.Gauges))
	for _, g := range s.Gauges {
		if isFinite(float64(g.Value)) {
			gauges = append(gauges, g)
		}
	}
	precise := make([]metrics.PrecisionGaugeValue, 0, len(s.PrecisionGauges))
	for _, g := range s.PrecisionGauges {
		if isFinite(g.Value) {
			precise = append(precise, g)
		}
	}
	s.Gauges, s.PrecisionGauges = gauges, precise
	return s
}

// isFinite reports whether JSON can have the number.
func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
