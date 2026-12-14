// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package watch

import (
	"context"
	"fmt"
	"io"
	"log"
	"reflect"
	"time"

	"github.com/hashicorp/go-hclog"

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

	// watchLoggerName is the name of the hclog logger. The logging package
	// does not have this name, because it is in the root module.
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

	return p.RunWithClientAndHclog(client, logger)
}

// RunWithClientAndHclog runs the watch plan with an external client and an
// hclog.Logger. The plan does not use its Datacenter, Token and LogOutput
// fields. The caller must configure the client.
func (p *Plan) RunWithClientAndHclog(client *consulapi.Client, logger hclog.Logger) error {
	var watchLogger hclog.Logger
	if logger == nil {
		watchLogger = newWatchLogger(nil)
	} else {
		watchLogger = logger.Named(watchLoggerName)
	}
	return p.run(client, hclogRunLogger{logger: watchLogger})
}

// RunWithClientAndLogger runs the watch plan with an external client and a
// standard logger. If logger is nil, the plan uses the standard logger of the
// log package.
//
// Deprecated: Use RunWithClientAndHclog.
func (p *Plan) RunWithClientAndLogger(client *consulapi.Client, logger *log.Logger) error {
	if logger == nil {
		logger = log.Default()
	}
	return p.run(client, stdRunLogger{logger: logger})
}

// runLogger writes the log messages of the run loop.
type runLogger interface {
	// watchFailed writes the error of a watch and the time to the next try.
	watchFailed(planType string, err error, retry time.Duration)
	// handlerIndexZero writes that Handler gets index 0, because the watch
	// does not use an index.
	handlerIndexZero()
}

// hclogRunLogger writes the log messages of the run loop to an hclog.Logger.
type hclogRunLogger struct {
	logger hclog.Logger
}

func (l hclogRunLogger) watchFailed(planType string, err error, retry time.Duration) {
	l.logger.Error("Watch errored", "type", planType, "error", err, "retry", retry)
}

func (l hclogRunLogger) handlerIndexZero() {
	l.logger.Error("Handler only supports index-based watches, but the watch is not index-based. Handler gets index 0.")
}

// stdRunLogger writes the log messages of the run loop to a log.Logger.
type stdRunLogger struct {
	logger *log.Logger
}

func (l stdRunLogger) watchFailed(planType string, err error, retry time.Duration) {
	l.logger.Printf("[ERR] consul.watch: Watch (type: %s) errored: %v, retry in %v", planType, err, retry)
}

func (l stdRunLogger) handlerIndexZero() {
	l.logger.Printf("[ERR] consul.watch: Handler only supports index-based watches, but the watch is not index-based. Handler gets index 0.")
}

// run calls the watcher until the plan stops, and gives each change to the
// handler.
func (p *Plan) run(client *consulapi.Client, logger runLogger) error {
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
func (p *Plan) backoff(blockParamVal BlockingParamVal, err error, failures int, logger runLogger) bool {
	if blockParamVal == nil {
		p.lastParamVal = nil
	} else {
		p.lastParamVal = blockParamVal.Next(p.lastParamVal)
	}
	retry := backoffTime(failures)
	logger.watchFailed(p.Type, err, retry)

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
func (p *Plan) handleResult(blockParamVal BlockingParamVal, result interface{}, logger runLogger) {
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
		logger.handlerIndexZero()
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

// newWatchLogger returns an hclog logger with the watch name that writes to
// output.
func newWatchLogger(output io.Writer) hclog.Logger {
	return hclog.New(&hclog.LoggerOptions{
		Name:   watchLoggerName,
		Output: output,
	})
}
