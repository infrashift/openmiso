// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package lib

import (
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/infrashift/openmiso/logging"

	"github.com/hashicorp/go-metrics"
	"github.com/hashicorp/go-multierror"
	"github.com/stretchr/testify/require"
)

func newCfg() TelemetryConfig {
	return TelemetryConfig{
		StatsdAddr:    "statsd.host:1234",
		StatsiteAddr:  "statsite.host:1234",
		DogstatsdAddr: "mydog.host:8125",
	}
}

func TestConfigureSinks(t *testing.T) {
	cfg := newCfg()
	extraSinks := []metrics.MetricSink{&metrics.BlackholeSink{}}
	sinks, err := configureSinks(cfg, nil, extraSinks)
	require.Error(t, err)
	// 4 sinks: statsd, statsite, inmem, extra sink (blackhole)
	require.Equal(t, 4, len(sinks))

	cfg = TelemetryConfig{
		DogstatsdAddr: "",
	}
	_, err = configureSinks(cfg, nil, nil)
	require.NoError(t, err)

}

func TestIsRetriableError(t *testing.T) {
	var err error
	err = multierror.Append(err, errors.New("an error"))
	r := isRetriableError(err)
	require.False(t, r)

	err = multierror.Append(err, &net.DNSError{
		IsNotFound: true,
	})
	r = isRetriableError(err)
	require.True(t, r)
}

func TestInitTelemetryRetrySuccess(t *testing.T) {
	logger, err := logging.Setup(&logging.Config{
		LogLevel: "INFO",
	}, os.Stdout)
	require.NoError(t, err)
	cfg := newCfg()
	_, err = InitTelemetry(&cfg, logger.Slog())
	require.Error(t, err)

	cfg.RetryFailedConfiguration = true
	metricsCfg, err := InitTelemetry(&cfg, logger.Slog())
	require.NoError(t, err)
	// TODO: we couldn't extract the metrics sinks from the
	// global metrics due to it's limitation
	// fanoutSink := metrics.Default()}
	metricsCfg.Cancel()
}

// TestRetryConfigureSinks_StopsWhenCanceled checks that the retry loop stops
// when its context ends. Before, the loop did not stop: it called configure
// again and again with no wait.
func TestRetryConfigureSinks_StopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	sinks := &fakeSinks{cancel: cancel, err: errors.New("the sink failed")}
	done := make(chan struct{})
	go func() {
		defer close(done)
		retryConfigureSinks(ctx, logging.NewDiscard(), sinks)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the retry loop did not stop after the cancel")
	}
	require.Equal(t, int32(1), sinks.calls.Load())
}

// TestRetryConfigureSinks_StopsWhenConfigured checks that the retry loop
// stops after one call that gives no error.
func TestRetryConfigureSinks_StopsWhenConfigured(t *testing.T) {
	sinks := &fakeSinks{}
	retryConfigureSinks(t.Context(), logging.NewDiscard(), sinks)
	require.Equal(t, int32(1), sinks.calls.Load())
}

// fakeSinks counts the calls of configure and returns err. When the test gives
// a cancel function, configure calls it.
type fakeSinks struct {
	calls  atomic.Int32
	cancel context.CancelFunc
	err    error
}

func (s *fakeSinks) configure() error {
	s.calls.Add(1)
	if s.cancel != nil {
		s.cancel()
	}
	return s.err
}
