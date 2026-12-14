// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package watch

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"time"

	consulapi "github.com/infrashift/openmiso/api"
)

const (
	// retryInterval is the base time of the backoff after a failed watch.
	retryInterval = 5 * time.Second

	// maxBackoffTime is the maximum time of the backoff. It stops the
	// exponential increase.
	maxBackoffTime = 180 * time.Second

	// maxBackoffFailures is the failure count at which the backoff gets to
	// maxBackoffTime: 5 s * 6 * 6 = 180 s. The count stops at this value, so
	// the backoff time cannot overflow.
	maxBackoffFailures = 6

	// watchLoggerName is the name of the default logger of a plan. The plan
	// gives it as the "@module" attribute, as the logging package of the root
	// module does for a handler with no names.
	watchLoggerName = "watch"
)

// Run runs the watch plan with the agent at address and the default client
// configuration.
func (p *Plan) Run(address string) error {
	return p.RunWithConfig(address, nil)
}

// RunWithConfig runs the watch plan with the agent at address. If conf is
// nil, the plan uses the default client configuration.
func (p *Plan) RunWithConfig(address string, conf *consulapi.Config) error {
	logger := p.Logger
	if logger == nil {
		logger = newWatchLogger(p.LogOutput)
	}

	// Make the client.
	p.address = address
	if conf == nil {
		conf = consulapi.DefaultConfigWithLogger(logger)
	}
	conf.Address = address
	conf.Datacenter = p.Datacenter
	conf.Token = p.Token
	client, err := consulapi.NewClient(conf)
	if err != nil {
		return fmt.Errorf("failed to connect to agent: %w", err)
	}

	return p.RunWithClientAndLogger(client, logger)
}

// RunWithClientAndLogger runs the watch plan with an external client and
// logger. If logger is nil, the plan uses slog.Default. The plan does not use
// its Datacenter, Token and LogOutput fields. The caller must configure the
// client.
func (p *Plan) RunWithClientAndLogger(client *consulapi.Client, logger *slog.Logger) error {
	if logger == nil {
		logger = newWatchLogger(nil)
	}
	return p.run(client, logger)
}

// run calls the watcher until the plan stops, and gives each change to the
// handler.
func (p *Plan) run(client *consulapi.Client, logger *slog.Logger) error {
	p.client = client

	failures := 0
	// semscope: allow(NASA-P10-02) the loop runs until Stop closes stopCh.
	for !p.shouldStop() {
		blockParamVal, result, err := p.Watcher(p)

		// The watcher can block for a long time, so examine the stop again.
		if p.shouldStop() {
			break
		}

		if err != nil {
			failures = min(failures+1, maxBackoffFailures)
			if !p.backoff(blockParamVal, err, failures, logger) {
				return nil
			}
			continue
		}

		failures = 0
		p.handleResult(blockParamVal, result, logger)
	}
	return nil
}

// backoff waits after a failed watch. The wait increases with the square of
// failures, up to maxBackoffTime. It returns false if the plan stops during
// the wait.
func (p *Plan) backoff(blockParamVal BlockingParamVal, err error, failures int, logger *slog.Logger) bool {
	if blockParamVal == nil {
		p.lastParamVal = nil
	} else {
		p.lastParamVal = blockParamVal.Next(p.lastParamVal)
	}
	retry := backoffTime(failures)
	logger.Error("Watch errored", "type", p.Type, "error", err, "retry", retry)

	select {
	case <-time.After(retry):
		return true
	case <-p.stopCh:
		return false
	}
}

// backoffTime returns the wait after failures failed watches in a row:
// retryInterval times the square of failures, up to maxBackoffTime.
func backoffTime(failures int) time.Duration {
	f := min(max(failures, 0), maxBackoffFailures)
	return min(retryInterval*time.Duration(f*f), maxBackoffTime)
}

// handleResult gives a changed result to the handler of the plan. It does
// nothing if the wait parameter or the result did not change.
func (p *Plan) handleResult(blockParamVal BlockingParamVal, result interface{}, logger *slog.Logger) {
	if p.lastParamVal != nil && p.lastParamVal.Equal(blockParamVal) {
		return
	}

	// Keep the new wait parameter, then compare the results.
	oldParamVal := p.lastParamVal
	p.lastParamVal = blockParamVal.Next(oldParamVal)
	if oldParamVal != nil && reflect.DeepEqual(p.lastResult, result) {
		return
	}

	p.lastResult = result
	if p.HybridHandler != nil {
		p.HybridHandler(blockParamVal, result)
		return
	}
	if p.Handler == nil {
		return
	}
	idx, ok := blockParamVal.(WaitIndexVal)
	if !ok {
		logger.Error("Handler only supports index-based watches, but the watch is not index-based. Handler gets index 0.")
	}
	p.Handler(uint64(idx), result)
}

// Stop stops the watch plan.
func (p *Plan) Stop() {
	p.stopLock.Lock()
	defer p.stopLock.Unlock()
	if p.stop {
		return
	}
	p.stop = true
	if p.cancelFunc != nil {
		p.cancelFunc()
	}
	close(p.stopCh)
}

// shouldStop returns true after Stop.
func (p *Plan) shouldStop() bool {
	select {
	case <-p.stopCh:
		return true
	default:
		return false
	}
}

// setCancelFunc keeps cancel, so that Stop can cancel the query that runs.
// After Stop, it calls cancel at once.
func (p *Plan) setCancelFunc(cancel context.CancelFunc) {
	p.stopLock.Lock()
	defer p.stopLock.Unlock()
	if p.shouldStop() {
		cancel()
		return
	}
	p.cancelFunc = cancel
}

// IsStopped returns true after Stop.
func (p *Plan) IsStopped() bool {
	p.stopLock.Lock()
	defer p.stopLock.Unlock()
	return p.stop
}

// newWatchLogger returns a logger with the watch name. It writes text lines to
// output. If output is nil, it uses slog.Default.
func newWatchLogger(output io.Writer) *slog.Logger {
	logger := slog.Default()
	if output != nil {
		logger = slog.New(slog.NewTextHandler(output, nil))
	}
	return logger.With("@module", watchLoggerName)
}
