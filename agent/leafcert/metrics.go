// SPDX-License-Identifier: MPL-2.0

package leafcert

import (
	"math"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-metrics/prometheus"

	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
)

// metricsInterval is the time between two updates of the gauges. It must be
// less than telemetry.prometheus_retention_time. If not, the gauges go away.
const metricsInterval = 30 * time.Second

// The parts of the names of the metrics of the leaf certificates.
const (
	metricPrefix            = "leaf-certs"
	metricExpiry            = "cert_expiry"
	metricRenewalFailure    = "cert_renewal_failure"
	metricRateLimitErrors   = "consecutive_rate_limit_errors"
	metricRenewalSuccess    = "renewal_success"
	metricRenewalFailed     = "renewal_failed"
	metricRenewalRateFailed = "rate_limited"
)

func metricKey(parts ...string) []string {
	return append([]string{metricPrefix}, parts...)
}

// Counters gives the definitions of the counters for Prometheus. The gauges have
// no definition, because a definition makes a series with the value 0 and no
// labels. An alert for the expiry date uses that series.
func Counters() []prometheus.CounterDefinition {
	return []prometheus.CounterDefinition{
		{Name: metricKey(metricRenewalSuccess), Help: "The number of leaf certificates that the CA signed for this agent"},
		{Name: metricKey(metricRenewalFailed), Help: "The number of leaf certificate requests that failed, without the rate limit of the CA"},
		{Name: metricKey(metricRenewalFailed, metricRenewalRateFailed), Help: "The number of leaf certificate requests that the rate limit of the CA refused"},
	}
}

// certIdentity has the labels of the gauges of one leaf certificate.
type certIdentity struct {
	partition, namespace, service, kind string
}

func identityOf(cert *structs.IssuedCert) certIdentity {
	id := certIdentity{
		partition: cert.PartitionOrDefault(),
		namespace: cert.NamespaceOrDefault(),
		service:   cert.Service,
		kind:      string(cert.Kind),
	}
	switch {
	case cert.Service != "":
		id.kind = "service"
	case cert.Agent != "":
		id.service, id.kind = cert.Agent, "agent"
	case cert.ServerURI != "":
		id.kind = "server"
	}
	return id
}

func (id certIdentity) labels(datacenter string) []metrics.Label {
	return []metrics.Label{
		{Name: "datacenter", Value: datacenter},
		{Name: "partition", Value: id.partition},
		{Name: "namespace", Value: id.namespace},
		{Name: "service", Value: id.service},
		{Name: "kind", Value: id.kind},
	}
}

// certHealth has the values of the gauges of one leaf certificate.
type certHealth struct {
	expiry          time.Duration
	failed          bool
	rateLimitErrors int
}

// health gives the values for each leaf certificate. Two certificates can have
// one identity, if their alternative names are different. Then the result has the
// worst value of the two.
func (m *Manager) health(now time.Time) map[certIdentity]certHealth {
	m.lock.RLock()
	certs := make([]*certData, 0, len(m.certs))
	for _, cd := range m.certs {
		certs = append(certs, cd)
	}
	m.lock.RUnlock()

	out := make(map[certIdentity]certHealth, len(certs))
	for _, cd := range certs {
		cd.lock.Lock()
		cert, rateLimitErrors := cd.value, cd.state.consecutiveRateLimitErrs
		failed := cd.lastFetchErr != nil || rateLimitErrors > 0
		cd.lock.Unlock()
		if cert == nil {
			continue
		}
		id := identityOf(cert)
		h := certHealth{expiry: cert.ValidBefore.Sub(now), failed: failed, rateLimitErrors: rateLimitErrors}
		if other, found := out[id]; found {
			h.expiry = min(h.expiry, other.expiry)
			h.failed = h.failed || other.failed
			h.rateLimitErrors = max(h.rateLimitErrors, other.rateLimitErrors)
		}
		out[id] = h
	}
	return out
}

// runMetricsLoop updates the gauges until the manager stops.
func (m *Manager) runMetricsLoop() {
	ticker := time.NewTicker(metricsInterval)
	defer ticker.Stop()
	var last map[certIdentity]certHealth
	// semscope: allow(NASA-P10-02) the loop ends when the manager stops.
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			last = m.emitGauges(last, time.Now())
		}
	}
}

// emitGauges sets the gauges of each leaf certificate. If a certificate of last is
// not there now, its gauges become NaN, so that an alert does not use them.
func (m *Manager) emitGauges(last map[certIdentity]certHealth, now time.Time) map[certIdentity]certHealth {
	current := m.health(now)
	for id, h := range current {
		failure := float32(0)
		if h.failed {
			failure = 1
		}
		m.setGauges(id, float32(h.expiry/time.Second), failure, float32(h.rateLimitErrors))
	}
	nan := float32(math.NaN())
	for id := range last {
		if _, found := current[id]; !found {
			m.setGauges(id, nan, nan, nan)
		}
	}
	return current
}

func (m *Manager) setGauges(id certIdentity, expiry, failure, rateLimitErrors float32) {
	labels := id.labels(m.config.Datacenter)
	metrics.SetGaugeWithLabels(metricKey(metricExpiry), expiry, labels)
	metrics.SetGaugeWithLabels(metricKey(metricRenewalFailure), failure, labels)
	metrics.SetGaugeWithLabels(metricKey(metricRateLimitErrors), rateLimitErrors, labels)
}

// countRenewal counts the result of one request for a leaf certificate. A wait
// that ends with no change is not a renewal.
func countRenewal(newCert *structs.IssuedCert, before, after fetchState, err error) {
	rateLimited := after.consecutiveRateLimitErrs > before.consecutiveRateLimitErrs ||
		(err != nil && err.Error() == consul.ErrRateLimited.Error())
	switch {
	case rateLimited:
		metrics.IncrCounter(metricKey(metricRenewalFailed, metricRenewalRateFailed), 1)
	case err != nil:
		metrics.IncrCounter(metricKey(metricRenewalFailed), 1)
	case newCert != nil:
		metrics.IncrCounter(metricKey(metricRenewalSuccess), 1)
	}
}
