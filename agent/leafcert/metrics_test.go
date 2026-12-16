// SPDX-License-Identifier: MPL-2.0

package leafcert

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/hashicorp/go-metrics"
	"github.com/stretchr/testify/require"

	"github.com/infrashift/openmiso/acl"
	"github.com/infrashift/openmiso/agent/consul"
	"github.com/infrashift/openmiso/agent/structs"
)

func TestIdentityOf(t *testing.T) {
	t.Parallel()
	tenant := acl.NewEnterpriseMetaWithPartition("p1", "team")
	for name, tc := range map[string]struct {
		cert structs.IssuedCert
		want certIdentity
	}{
		"service": {structs.IssuedCert{Service: "web"}, certIdentity{"default", "default", "web", "service"}},
		"tenant":  {structs.IssuedCert{Service: "web", EnterpriseMeta: tenant}, certIdentity{"p1", "team", "web", "service"}},
		"agent":   {structs.IssuedCert{Agent: "node1"}, certIdentity{"default", "default", "node1", "agent"}},
		"server":  {structs.IssuedCert{ServerURI: "spiffe://x"}, certIdentity{"default", "default", "", "server"}},
		"gateway": {structs.IssuedCert{Kind: structs.ServiceKindMeshGateway}, certIdentity{"default", "default", "", "mesh-gateway"}},
	} {
		require.Equal(t, tc.want, identityOf(&tc.cert), name)
	}
}

func TestManager_Health(t *testing.T) {
	t.Parallel()
	now := time.Now()
	m, _ := testManager(t, nil)
	put := func(key, service string, expiry time.Duration, state fetchState, err error) {
		cd := m.getCertData(key)
		cd.Update(&structs.IssuedCert{Service: service, ValidBefore: now.Add(expiry)}, state, err)
	}
	put("a", "web", time.Hour, fetchState{}, nil)
	put("b", "db", time.Hour, fetchState{}, errors.New("no servers"))
	put("c", "api", time.Hour, fetchState{consecutiveRateLimitErrs: 2}, nil)
	// Two certificates with one identity.
	put("d", "two", 2*time.Hour, fetchState{}, errors.New("no servers"))
	put("e", "two", -time.Minute, fetchState{consecutiveRateLimitErrs: 1}, nil)
	m.getCertData("no certificate")

	id := func(service string) certIdentity { return certIdentity{"default", "default", service, "service"} }
	require.Equal(t, map[certIdentity]certHealth{
		id("web"): {expiry: time.Hour},
		id("db"):  {expiry: time.Hour, failed: true},
		id("api"): {expiry: time.Hour, failed: true, rateLimitErrors: 2},
		id("two"): {expiry: -time.Minute, failed: true, rateLimitErrors: 1},
	}, m.health(now))
}

// TestManager_Metrics is not parallel, because it changes the global metrics.
func TestManager_Metrics(t *testing.T) {
	sink := metrics.NewInmemSink(time.Hour, time.Hour)
	conf := metrics.DefaultConfig("miso")
	conf.EnableHostname, conf.EnableRuntimeMetrics = false, false
	_, err := metrics.NewGlobal(conf, sink)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, resetErr := metrics.NewGlobal(conf, &metrics.BlackholeSink{})
		require.NoError(t, resetErr)
	})
	gauge := func(name string) float32 {
		data := sink.Data()[0]
		data.RLock()
		defer data.RUnlock()
		const labels = ";datacenter=dc1;partition=default;namespace=default;service=metrics-web;kind=service"
		value, found := data.Gauges["miso.leaf-certs."+name+labels]
		require.True(t, found, name)
		return value.Value
	}
	counter := func(name string) int {
		data := sink.Data()[0]
		data.RLock()
		defer data.RUnlock()
		value, found := data.Counters["miso.leaf-certs."+name]
		if !found {
			return 0
		}
		return value.Count
	}

	m, signer := testManager(t, func(c *Config) { c.Datacenter = "dc1" })
	signer.UpdateCA(t, nil)
	req := &ConnectCALeafRequest{Datacenter: "dc1", Service: "metrics-web"}

	signer.SetSignCallErrors(consul.ErrRateLimited, errors.New("no servers"))
	for range 2 {
		_, _, err = m.testGet(req)
		require.Error(t, err)
	}
	require.Equal(t, 1, counter("renewal_failed.rate_limited"))
	require.Equal(t, 1, counter("renewal_failed"))
	_, cert, err := m.testGet(req)
	require.NoError(t, err)
	require.Equal(t, 1, counter("renewal_success"))

	last := m.emitGauges(nil, cert.ValidBefore.Add(-time.Hour))
	require.InDelta(t, 3600, gauge("cert_expiry"), 1)
	require.Zero(t, gauge("cert_renewal_failure"))
	require.Zero(t, gauge("consecutive_rate_limit_errors"))

	// The certificate is not in the manager now.
	m.lock.Lock()
	clear(m.certs)
	m.lock.Unlock()
	require.Empty(t, m.emitGauges(last, time.Now()))
	require.True(t, math.IsNaN(float64(gauge("cert_expiry"))))
}
